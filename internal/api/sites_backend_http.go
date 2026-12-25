package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/weborpanel/webor/internal/auth"
	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/helper"
	"github.com/weborpanel/webor/internal/ipc"
	"github.com/weborpanel/webor/internal/ports"
	"github.com/weborpanel/webor/internal/providers/systemd"
	"github.com/weborpanel/webor/internal/sites"
)

func (s *Server) mountBackendRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sites/{name}/routes", s.handleListBackends)
	mux.HandleFunc("POST /api/sites/{name}/routes", s.handleCreateBackend)
	mux.HandleFunc("GET /api/sites/{name}/routes/{id}", s.handleGetBackendByID)
	mux.HandleFunc("PATCH /api/sites/{name}/routes/{id}", s.handlePatchBackendByID)
	mux.HandleFunc("DELETE /api/sites/{name}/routes/{id}", s.handleDeleteBackendByID)
	mux.HandleFunc("POST /api/sites/{name}/routes/{id}/deploy", s.handleDeployBackendByID)
	mux.HandleFunc("POST /api/sites/{name}/routes/{id}/deploy-zip", s.handleDeployBackendZipByID)
	mux.HandleFunc("POST /api/sites/{name}/routes/{id}/restart", s.handleRestartBackendByID)
	mux.HandleFunc("GET /api/sites/{name}/routes/{id}/fs", s.handleListBackendFS)

}

func backendView(domain string, b *config.SiteRoute, active bool) map[string]any {
	if b == nil || !b.Enabled {
		return map[string]any{"enabled": false, "active": false}
	}
	config.NormalizeRoute(b)
	out := map[string]any{
		"enabled":      true,
		"name":         b.Name,
		"path":         b.Path,
		"handler":      b.Handler,
		"paths":        b.RoutePathPrefixes(),
		"websocket":    b.WebSocket,
		"exec":         b.Exec,
		"port":         b.Port,
		"listen":       fmt.Sprintf("127.0.0.1:%d", b.Port),
		"active":       active,
		"unit":         systemd.HTTPBackendUnitName(domain, b.Name),
		"runtime":      runtimeView(b.Runtime),
		"strip_prefix": b.StripPrefix,
		"spa_fallback": b.SpaFallback,
		"persist":      b.Persist,
	}
	if b.Handler == config.RouteHandlerStatic {
		out["dir"] = b.Dir
	} else {
		out["dir"] = "apis/" + b.Name
	}
	return out
}

func (s *Server) handleListBackends(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	site, _, ok := cfg.FindSite(name)
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	apps := site.AppRoutes()
	list := make([]map[string]any, 0, len(apps))
	for i := range apps {
		b := apps[i]
		active := s.httpBackendActive(name, b.Name)
		list = append(list, backendView(name, &b, active))
	}
	out := map[string]any{"ok": true, "routes": list}
	// Hint for UI empty state: default site root files (not a process path).
	for _, r := range site.EnabledRoutes() {
		cp := r
		config.NormalizeRoute(&cp)
		if cp.Handler != config.RouteHandlerStatic {
			continue
		}
		for _, p := range cp.RoutePathPrefixes() {
			if p == "/" {
				dir := strings.TrimSpace(cp.Dir)
				if dir == "" {
					dir = "public"
				}
				out["static_root"] = map[string]any{
					"path":         "/",
					"dir":          dir,
					"serving":      true,
					"spa_fallback": cp.SpaFallback,
				}
				break
			}
		}
		if _, ok := out["static_root"]; ok {
			break
		}
	}
	s.writeJSON(w, 200, out)
}

func (s *Server) handleCreateBackend(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	var body struct {
		Name        string   `json:"name"`
		Path        string   `json:"path"`
		Paths       []string `json:"paths"`
		Handler     string   `json:"handler"`
		WebSocket   *bool    `json:"websocket"`
		Exec        string   `json:"exec"`
		Port        int      `json:"port"`
		Dir         string   `json:"dir"`
		SpaFallback *bool    `json:"spa_fallback"`
		StripPrefix *bool    `json:"strip_prefix"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Port != 0 {
		s.writeErr(w, 400, "port is assigned automatically; do not send port")
		return
	}

	sitesMu.Lock()
	defer sitesMu.Unlock()
	cfg, err := s.loadOrEmptyConfig()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	site, idx, ok := cfg.FindSite(name)
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	if site.Type != config.SiteTypeStatic {
		s.writeErr(w, 400, "backend is only supported on static sites")
		return
	}
	if len(site.AppRoutes()) >= config.MaxBackends {
		s.writeErr(w, 400, fmt.Sprintf("at most %d app routes allowed", config.MaxBackends))
		return
	}

	ws := true
	if body.WebSocket != nil {
		ws = *body.WebSocket
	}
	handler := strings.ToLower(strings.TrimSpace(body.Handler))
	if handler == "" {
		handler = config.RouteHandlerApp
	}
	path := body.Path
	b := config.SiteRoute{
		Name:      strings.TrimSpace(body.Name),
		Enabled:   true,
		Handler:   handler,
		Path:      path,
		Paths:     body.Paths,
		WebSocket: ws,
		Exec:      body.Exec,
		Dir:       body.Dir,
	}
	if body.SpaFallback != nil {
		b.SpaFallback = *body.SpaFallback
	}
	if body.StripPrefix != nil {
		b.StripPrefix = *body.StripPrefix
	}
	if handler == config.RouteHandlerApp {
		port, err := ports.Allocate(cfg)
		if err != nil {
			s.writeErr(w, 500, err.Error())
			return
		}
		b.Port = port
	}
	// IDs are always auto-generated from the path; never ask the user for one.
	config.NormalizeRoute(&b)
	if b.Name == "" {
		b.Name = config.RouteNameFromPath(b.Path)
	}
	// Whole-host app replaces the static catch-all at "/".
	base := make([]config.SiteRoute, 0, len(site.Routes))
	for _, existing := range site.Routes {
		if b.Handler == config.RouteHandlerApp {
			ownsRoot := false
			for _, pref := range b.RoutePathPrefixes() {
				if pref == "/" {
					ownsRoot = true
					break
				}
			}
			if ownsRoot && existing.Handler == config.RouteHandlerStatic {
				skip := false
				for _, pref := range existing.RoutePathPrefixes() {
					if pref == "/" {
						skip = true
						break
					}
				}
				if skip {
					continue
				}
			}
		}
		base = append(base, existing)
	}
	b.Name = config.UniqueRouteName(b.Name, func(id string) bool {
		for _, existing := range base {
			if strings.EqualFold(existing.Name, id) {
				return true
			}
		}
		return false
	})
	trial := append(append([]config.SiteRoute{}, base...), b)
	if err := config.ValidateSiteRoutes(config.SiteTypeStatic, trial); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	cfg.Sites[idx].Routes = trial
	if err := config.Save(s.configPath(), cfg); err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if b.Handler == config.RouteHandlerApp {
		if _, err := s.ensureHTTPBackend(cfg.Sites[idx], b); err != nil {
			_ = err
		}
	}
	if err := s.applyCaddy(cfg); err != nil {
		s.writeErr(w, 500, "caddy reload: "+err.Error())
		return
	}
	active := b.Handler == config.RouteHandlerApp && s.httpBackendActive(name, b.Name)
	s.writeJSON(w, 200, map[string]any{
		"ok":    true,
		"route": backendView(name, &b, active),
	})
}

func (s *Server) handleGetBackendByID(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	site, _, ok := cfg.FindSite(name)
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	b, _, ok := site.FindRoute(id)
	if !ok {
		s.writeErr(w, 404, "backend not found")
		return
	}
	active := s.httpBackendActive(name, b.Name)
	s.writeJSON(w, 200, map[string]any{"ok": true, "route": backendView(name, &b, active)})
}

func (s *Server) handlePatchBackendByID(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	patch, err := decodeBackendPatch(r)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if patch.Port != 0 {
		s.writeErr(w, 400, "port cannot be changed; detach and re-attach to get a new port")
		return
	}

	sitesMu.Lock()
	defer sitesMu.Unlock()
	cfg, err := s.loadOrEmptyConfig()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	site, idx, ok := cfg.FindSite(name)
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	b, bIdx, ok := site.FindRoute(id)
	if !ok {
		s.writeErr(w, 404, "backend not found")
		return
	}
	applyBackendPatch(&b, patch)
	config.NormalizeRoute(&b)
	trial := append([]config.SiteRoute{}, site.Routes...)
	trial[bIdx] = b
	if err := config.ValidateSiteRoutes(config.SiteTypeStatic, trial); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if b.HasNodeRuntime() && b.Runtime.Command == "" {
		if err := s.ensureNodeRuntime(b.Runtime.Version); err != nil {
			s.writeErr(w, 400, err.Error())
			return
		}
	}
	cfg.Sites[idx].Routes = trial
	if err := config.Save(s.configPath(), cfg); err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	// Static routes have no process unit — only app handlers need ensureHTTPBackend.
	if b.Handler == config.RouteHandlerApp {
		if _, err := s.ensureHTTPBackend(cfg.Sites[idx], b); err != nil {
			s.writeErr(w, 400, err.Error())
			return
		}
	}
	if err := s.applyCaddy(cfg); err != nil {
		s.writeErr(w, 500, "caddy reload: "+err.Error())
		return
	}
	active := b.Handler == config.RouteHandlerApp && s.httpBackendActive(name, b.Name)
	s.writeJSON(w, 200, map[string]any{"ok": true, "route": backendView(name, &b, active)})
}

func (s *Server) handleDeleteBackendByID(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))

	sitesMu.Lock()
	defer sitesMu.Unlock()
	cfg, err := s.loadOrEmptyConfig()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	site, idx, ok := cfg.FindSite(name)
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	b, bIdx, ok := site.FindRoute(id)
	if !ok {
		s.writeJSON(w, 200, map[string]any{"ok": true, "route": backendView(name, nil, false)})
		return
	}
	config.NormalizeRoute(&b)
	if b.Handler != config.RouteHandlerApp {
		// Static catch-all is reinjected on Save; "deleting" it looked like success with no change.
		s.writeErr(w, 400, "static site root is not a serving path; add an app at / to replace it, or remove only process paths")
		return
	}
	_ = s.removeHTTPBackend(name, id)
	cfg.Sites[idx].Routes = append(site.Routes[:bIdx], site.Routes[bIdx+1:]...)
	if err := config.Save(s.configPath(), cfg); err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if err := s.applyCaddy(cfg); err != nil {
		s.writeErr(w, 500, "caddy reload: "+err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "route": backendView(name, nil, false)})
}

func (s *Server) handleRestartBackendByID(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))

	sitesMu.Lock()
	_, site, err := s.findSite(name)
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if site == nil {
		s.writeErr(w, 404, "site not found")
		return
	}
	b, _, ok := site.FindRoute(id)
	if !ok {
		s.writeErr(w, 404, "backend not found")
		return
	}
	if err := s.ensureAppRouteReady(*site, b); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if err := s.restartHTTPBackend(name, id); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	active := s.httpBackendActive(name, id)
	s.writeJSON(w, 200, map[string]any{
		"ok":    true,
		"route": backendView(name, &b, active),
	})
}

func (s *Server) handleDeployBackendByID(w http.ResponseWriter, r *http.Request) {
	s.deployBackendBinary(w, r, r.PathValue("id"))
}

func (s *Server) handleDeployBackendZipByID(w http.ResponseWriter, r *http.Request) {
	s.deployBackendZip(w, r, r.PathValue("id"))
}

func (s *Server) handleListBackendFS(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	path := strings.TrimSpace(r.URL.Query().Get("path"))

	sitesMu.Lock()
	_, site, err := s.findSite(name)
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if site == nil {
		s.writeErr(w, 404, "site not found")
		return
	}
	if _, _, ok := site.FindRoute(id); !ok {
		s.writeErr(w, 404, "backend not found")
		return
	}
	entries, err := s.listAPIDir(name, id, path)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{
		"ok":      true,
		"path":    path,
		"entries": entries,
	})
}

// --- legacy single-backend wrappers ---

func (s *Server) legacySingleBackend(site config.Site) (config.SiteRoute, error) {
	enabled := site.AppRoutes()
	if len(enabled) == 0 {
		return config.SiteRoute{}, fmt.Errorf("backend not attached")
	}
	if len(enabled) > 1 {
		return config.SiteRoute{}, fmt.Errorf("multiple app routes configured; use /routes/{name}")
	}
	return enabled[0], nil
}

func (s *Server) handleGetBackendLegacy(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	site, _, ok := cfg.FindSite(name)
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	enabled := site.AppRoutes()
	if len(enabled) == 0 {
		s.writeJSON(w, 200, map[string]any{"ok": true, "route": backendView(name, nil, false)})
		return
	}
	if len(enabled) > 1 {
		s.writeErr(w, 409, "multiple app routes configured; use GET /routes")
		return
	}
	b := enabled[0]
	active := s.httpBackendActive(name, b.Name)
	s.writeJSON(w, 200, map[string]any{"ok": true, "route": backendView(name, &b, active)})
}

func (s *Server) handleAttachBackendLegacy(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	site, _, ok := cfg.FindSite(name)
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	if len(site.AppRoutes()) > 0 {
		s.writeErr(w, 409, "route already attached; use POST /routes to add another")
		return
	}
	s.handleCreateBackend(w, r)
}

func (s *Server) handlePatchBackendLegacy(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	site, _, ok := cfg.FindSite(name)
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	b, err := s.legacySingleBackend(site)
	if err != nil {
		if strings.Contains(err.Error(), "multiple") {
			s.writeErr(w, 409, err.Error())
		} else {
			s.writeErr(w, 404, err.Error())
		}
		return
	}
	r.SetPathValue("id", b.Name)
	s.handlePatchBackendByID(w, r)
}

func (s *Server) handleDetachBackendLegacy(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	site, _, ok := cfg.FindSite(name)
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	enabled := site.AppRoutes()
	if len(enabled) == 0 {
		s.writeJSON(w, 200, map[string]any{"ok": true, "route": backendView(name, nil, false)})
		return
	}
	if len(enabled) > 1 {
		s.writeErr(w, 409, "multiple app routes configured; use DELETE /routes/{name}")
		return
	}
	r.SetPathValue("id", enabled[0].Name)
	s.handleDeleteBackendByID(w, r)
}

func (s *Server) handleDeployBackendLegacy(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	sitesMu.Lock()
	_, site, err := s.findSite(name)
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if site == nil {
		s.writeErr(w, 404, "site not found")
		return
	}
	b, err := s.legacySingleBackend(*site)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.deployBackendBinary(w, r, b.Name)
}

func (s *Server) handleDeployBackendZipLegacy(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	sitesMu.Lock()
	_, site, err := s.findSite(name)
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if site == nil {
		s.writeErr(w, 404, "site not found")
		return
	}
	b, err := s.legacySingleBackend(*site)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.deployBackendZip(w, r, b.Name)
}

// --- shared deploy / helpers ---

type backendPatch struct {
	Path         *string
	Paths        []string
	PathsSet     bool
	WebSocket    *bool
	Exec         *string
	Port         int
	SpaFallback  *bool
	StripPrefix  *bool
	RuntimeKind  *string
	RuntimeVer   *string
	RuntimeCmd   *string
	ClearRuntime bool
	RuntimeSet   bool
	Persist      []string
	PersistSet   bool
}

func decodeBackendPatch(r *http.Request) (backendPatch, error) {
	var body backendPatch
	raw := map[string]json.RawMessage{}
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil && err != io.EOF {
		return body, fmt.Errorf("invalid json")
	}
	if v, ok := raw["path"]; ok {
		var p string
		_ = json.Unmarshal(v, &p)
		body.Path = &p
	}
	if v, ok := raw["spa_fallback"]; ok {
		var sp bool
		_ = json.Unmarshal(v, &sp)
		body.SpaFallback = &sp
	}
	if v, ok := raw["strip_prefix"]; ok {
		var sp bool
		_ = json.Unmarshal(v, &sp)
		body.StripPrefix = &sp
	}
	if v, ok := raw["paths"]; ok {
		_ = json.Unmarshal(v, &body.Paths)
		body.PathsSet = true
	}
	if v, ok := raw["websocket"]; ok {
		var ws bool
		_ = json.Unmarshal(v, &ws)
		body.WebSocket = &ws
	}
	if v, ok := raw["exec"]; ok {
		var e string
		_ = json.Unmarshal(v, &e)
		body.Exec = &e
	}
	if v, ok := raw["port"]; ok {
		_ = json.Unmarshal(v, &body.Port)
	}
	if v, ok := raw["clear_runtime"]; ok {
		_ = json.Unmarshal(v, &body.ClearRuntime)
		body.RuntimeSet = true
	}
	if v, ok := raw["persist"]; ok {
		if err := json.Unmarshal(v, &body.Persist); err != nil {
			return body, fmt.Errorf("invalid persist")
		}
		body.PersistSet = true
	}
	if v, ok := raw["runtime"]; ok {
		body.RuntimeSet = true
		var rt struct {
			Kind    string `json:"kind"`
			Version string `json:"version"`
			Command string `json:"command"`
			Clear   bool   `json:"clear"`
		}
		if err := json.Unmarshal(v, &rt); err != nil {
			return body, fmt.Errorf("invalid runtime")
		}
		if rt.Clear || strings.TrimSpace(rt.Kind) == "" {
			body.ClearRuntime = true
		} else {
			body.RuntimeKind = &rt.Kind
			body.RuntimeVer = &rt.Version
			body.RuntimeCmd = &rt.Command
		}
	}
	return body, nil
}

func applyBackendPatch(b *config.SiteRoute, body backendPatch) {
	if body.Path != nil {
		b.Path = *body.Path
	}
	if body.PathsSet {
		b.Paths = body.Paths
	}
	if body.WebSocket != nil {
		b.WebSocket = *body.WebSocket
	}
	if body.SpaFallback != nil {
		b.SpaFallback = *body.SpaFallback
	}
	if body.StripPrefix != nil {
		b.StripPrefix = *body.StripPrefix
	}
	if body.Exec != nil {
		b.Exec = *body.Exec
	}
	if body.PersistSet {
		b.Persist = body.Persist
	}
	if body.RuntimeSet {
		if body.ClearRuntime {
			b.Runtime = nil
		} else if body.RuntimeKind != nil {
			rt := &config.SiteRuntime{
				Kind:    *body.RuntimeKind,
				Version: "",
				Command: "",
			}
			if body.RuntimeVer != nil {
				rt.Version = *body.RuntimeVer
			}
			if body.RuntimeCmd != nil {
				rt.Command = *body.RuntimeCmd
			}
			b.Runtime = rt
		}
	}
}

func (s *Server) deployBackendBinary(w http.ResponseWriter, r *http.Request, id string) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	id = strings.ToLower(strings.TrimSpace(id))
	if !s.requireSiteScope(w, r, name, auth.ScopeDeploy) {
		return
	}

	sitesMu.Lock()
	_, site, err := s.findSite(name)
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if site == nil {
		s.writeErr(w, 404, "site not found")
		return
	}
	if site.Type != config.SiteTypeStatic {
		s.writeErr(w, 400, "attach an HTTP backend before deploying")
		return
	}
	route, _, ok := site.FindRoute(id)
	if !ok {
		s.writeErr(w, 400, "attach an HTTP backend before deploying")
		return
	}
	if err := s.ensureAppRouteReady(*site, route); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}

	maxBytes, limitLabel := siteUploadMax(site)
	if err := r.ParseMultipartForm(uploadMultipartMemory); err != nil {
		s.writeErr(w, 400, "invalid multipart form")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		s.writeErr(w, 400, "file is required")
		return
	}
	defer file.Close()

	dir := filepath.Join(s.uploadsRoot(), name, id)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		s.writeErr(w, 500, "upload dir: "+err.Error())
		return
	}
	staged := filepath.Join(dir, sites.DefaultAppBinary)
	tmp := staged + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	n, err := io.Copy(out, uploadLimitReader(file, maxBytes))
	closeErr := out.Close()
	if err != nil {
		_ = os.Remove(tmp)
		s.writeErr(w, 400, "read upload")
		return
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		s.writeErr(w, 500, closeErr.Error())
		return
	}
	if uploadTooBig(n, maxBytes) {
		_ = os.Remove(tmp)
		s.writeErr(w, 400, uploadLimitMessage(limitLabel))
		return
	}
	if err := os.Rename(tmp, staged); err != nil {
		_ = os.Remove(tmp)
		s.writeErr(w, 500, err.Error())
		return
	}

	res, err := s.deployHTTPBackend(name, id, staged)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if err := s.reloadCaddyAfterDeploy(); err != nil {
		s.writeErr(w, 500, "caddy reload: "+err.Error())
		return
	}
	active := s.httpBackendActive(name, id)
	s.writeJSON(w, 200, map[string]any{
		"ok":     true,
		"binary": res.Binary,
		"id":     id,
		"active": active,
	})
}

func (s *Server) deployBackendZip(w http.ResponseWriter, r *http.Request, id string) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	id = strings.ToLower(strings.TrimSpace(id))
	if !s.requireSiteScope(w, r, name, auth.ScopeDeploy) {
		return
	}

	sitesMu.Lock()
	_, site, err := s.findSite(name)
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if site == nil {
		s.writeErr(w, 404, "site not found")
		return
	}
	if site.Type != config.SiteTypeStatic {
		s.writeErr(w, 400, "attach an HTTP backend before deploying")
		return
	}
	route, _, ok := site.FindRoute(id)
	if !ok {
		s.writeErr(w, 400, "attach an HTTP backend before deploying")
		return
	}
	config.NormalizeRoute(&route)
	if err := s.ensureAppRouteReady(*site, route); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}

	maxBytes, limitLabel := siteUploadMax(site)
	if err := r.ParseMultipartForm(uploadMultipartMemory); err != nil {
		s.writeErr(w, 400, "invalid multipart form")
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		s.writeErr(w, 400, "file is required")
		return
	}
	defer file.Close()
	fname := ""
	if hdr != nil {
		fname = hdr.Filename
	}
	if !strings.HasSuffix(strings.ToLower(fname), ".zip") {
		s.writeErr(w, 400, "file must be a .zip archive")
		return
	}

	dir := filepath.Join(s.uploadsRoot(), name, id)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		s.writeErr(w, 500, "upload dir: "+err.Error())
		return
	}
	staged := filepath.Join(dir, "backend-bundle.zip")
	tmp := staged + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	n, err := io.Copy(out, uploadLimitReader(file, maxBytes))
	closeErr := out.Close()
	if err != nil {
		_ = os.Remove(tmp)
		s.writeErr(w, 400, "read upload")
		return
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		s.writeErr(w, 500, closeErr.Error())
		return
	}
	if uploadTooBig(n, maxBytes) {
		_ = os.Remove(tmp)
		s.writeErr(w, 400, uploadLimitMessage(limitLabel))
		return
	}
	if err := os.Rename(tmp, staged); err != nil {
		_ = os.Remove(tmp)
		s.writeErr(w, 500, err.Error())
		return
	}

	res, err := s.deployHTTPBackendZip(name, id, staged, route.Persist)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if err := s.reloadCaddyAfterDeploy(); err != nil {
		s.writeErr(w, 500, "caddy reload: "+err.Error())
		return
	}
	active := s.httpBackendActive(name, id)
	s.writeJSON(w, 200, map[string]any{
		"ok":     true,
		"root":   res.Root,
		"id":     id,
		"active": active,
	})
}

func (s *Server) reloadCaddyAfterDeploy() error {
	if s.CaddyConfigPath == "" {
		return nil
	}
	sitesMu.Lock()
	defer sitesMu.Unlock()
	cfg, err := s.loadOrEmptyConfig()
	if err != nil {
		return err
	}
	return s.applyCaddy(cfg)
}

func (s *Server) ensureAppRouteReady(site config.Site, route config.SiteRoute) error {
	config.NormalizeRoute(&route)
	if route.Handler != config.RouteHandlerApp {
		return fmt.Errorf("route %s is static; apply webor.yaml or add an app serving path", route.Name)
	}
	if route.HasNodeRuntime() && route.Runtime != nil && route.Runtime.Command == "" {
		if err := s.ensureNodeRuntime(route.Runtime.Version); err != nil {
			return err
		}
	}
	_, err := s.ensureHTTPBackend(site, route)
	return err
}

func (s *Server) ensureHTTPBackend(site config.Site, backend config.SiteRoute) (*helper.EnsureHTTPBackendResult, error) {
	if !backend.Enabled {
		return nil, fmt.Errorf("backend not set")
	}
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.EnsureHTTPBackendArgs{
			Domain:    site.Name,
			ID:        backend.Name,
			Prefix:    backend.Path,
			Paths:     backend.Paths,
			WebSocket: backend.WebSocket,
			Exec:      backend.Exec,
			Port:      backend.Port,
			Runtime:   backend.Runtime,
			Limits:    site.Limits,
			EnvFile:   site.EnvFile,
		})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{
			ID: "panel", Operation: ipc.OpEnsureHTTPBackend, Args: raw,
		})
		if err != nil {
			return nil, err
		}
		if !resp.OK {
			return nil, fmt.Errorf("%s", resp.Error)
		}
		var res helper.EnsureHTTPBackendResult
		_ = json.Unmarshal([]byte(resp.Message), &res)
		return &res, nil
	}
	return s.ops().EnsureHTTPBackend(site, backend)
}

func (s *Server) removeHTTPBackend(domain, id string) error {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.RemoveHTTPBackendArgs{Domain: domain, ID: id})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{
			ID: "panel", Operation: ipc.OpRemoveHTTPBackend, Args: raw,
		})
		if err != nil {
			return err
		}
		if !resp.OK {
			return fmt.Errorf("%s", resp.Error)
		}
		return nil
	}
	return s.ops().RemoveHTTPBackend(domain, id)
}

func (s *Server) removeAllHTTPBackends(site config.Site) {
	for _, b := range site.AppRoutes() {
		_ = s.removeHTTPBackend(site.Name, b.Name)
	}
}

func (s *Server) deployHTTPBackend(domain, id, binaryPath string) (*helper.DeployHTTPBackendResult, error) {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.DeployHTTPBackendArgs{Domain: domain, ID: id, BinaryPath: binaryPath})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{
			ID: "panel", Operation: ipc.OpDeployHTTPBackend, Args: raw,
		})
		if err != nil {
			return nil, err
		}
		if !resp.OK {
			return nil, fmt.Errorf("%s", resp.Error)
		}
		var res helper.DeployHTTPBackendResult
		if err := json.Unmarshal([]byte(resp.Message), &res); err != nil {
			return nil, err
		}
		return &res, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	return s.ops().DeployHTTPBackend(ctx, domain, id, binaryPath)
}

func (s *Server) deployHTTPBackendZip(domain, id, zipPath string, persist []string) (*helper.DeployHTTPBackendZipResult, error) {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.DeployHTTPBackendZipArgs{Domain: domain, ID: id, ZipPath: zipPath, Persist: persist})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{
			ID: "panel", Operation: ipc.OpDeployHTTPBackendZip, Args: raw,
		})
		if err != nil {
			return nil, err
		}
		if !resp.OK {
			return nil, fmt.Errorf("%s", resp.Error)
		}
		var res helper.DeployHTTPBackendZipResult
		if err := json.Unmarshal([]byte(resp.Message), &res); err != nil {
			return nil, err
		}
		return &res, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	return s.ops().DeployHTTPBackendZip(ctx, domain, id, zipPath, persist)
}

func (s *Server) restartHTTPBackend(domain, id string) error {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.RestartHTTPBackendArgs{Domain: domain, ID: id})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{
			ID: "panel", Operation: ipc.OpRestartHTTPBackend, Args: raw,
		})
		if err != nil {
			return err
		}
		if !resp.OK {
			return fmt.Errorf("%s", resp.Error)
		}
		return nil
	}
	return s.ops().RestartHTTPBackend(domain, id)
}

func (s *Server) httpBackendActive(domain, id string) bool {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.HTTPBackendStatusArgs{Domain: domain, ID: id})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{
			ID: "panel", Operation: ipc.OpHTTPBackendStatus, Args: raw,
		})
		if err != nil || !resp.OK {
			return false
		}
		var st struct {
			Active bool `json:"active"`
		}
		_ = json.Unmarshal([]byte(resp.Message), &st)
		return st.Active
	}
	return s.ops().HTTPBackendActive(domain, id)
}

func (s *Server) listAPIDir(domain, id, path string) ([]helper.PublicFSEntry, error) {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.ListAPIDirArgs{Domain: domain, ID: id, Path: path})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{
			ID: "panel", Operation: ipc.OpListAPIDir, Args: raw,
		})
		if err != nil {
			return nil, err
		}
		if !resp.OK {
			return nil, fmt.Errorf("%s", resp.Error)
		}
		var entries []helper.PublicFSEntry
		if err := json.Unmarshal([]byte(resp.Message), &entries); err != nil {
			return nil, err
		}
		return entries, nil
	}
	return s.ops().ListAPIDir(domain, id, path)
}
