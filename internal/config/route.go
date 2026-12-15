package config

import (
	"fmt"
	"regexp"
	"strings"
)

// Route handlers and port pool for app routes.
const (
	RouteHandlerStatic = "static"
	RouteHandlerApp    = "app"
	// RouteExecUpstream marks an app route that reverse_proxies to another
	// process's port (no local unit). Used by site-manage serve=proxy tenants.
	RouteExecUpstream = "upstream"

	RoutePortMin = 20000
	RoutePortMax = 29999
	MaxAppRoutes = 8

	// Aliases used by systemd/IPC unit code.
	BackendPortMin = RoutePortMin
	BackendPortMax = RoutePortMax
	MaxBackends    = MaxAppRoutes
)

var (
	routePathRE = regexp.MustCompile(`^/[A-Za-z0-9._/-]*$`)
	routeNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

// SiteRoute is one path handler on a static site (files or proxied app).
type SiteRoute struct {
	Name        string       `yaml:"name,omitempty"`
	Path        string       `yaml:"path,omitempty"` // primary path prefix
	Paths       []string     `yaml:"paths,omitempty"`
	Handler     string       `yaml:"handler,omitempty"` // static | app
	Enabled     bool         `yaml:"enabled,omitempty"`
	Dir         string       `yaml:"dir,omitempty"`          // static only
	SpaFallback bool         `yaml:"spa_fallback,omitempty"` // static only
	Exec        string       `yaml:"exec,omitempty"`         // app only
	Port        int          `yaml:"port,omitempty"`         // app only; assigned by Webor
	WebSocket   bool         `yaml:"websocket,omitempty"`
	Runtime     *SiteRuntime `yaml:"runtime,omitempty"`
	StripPrefix bool         `yaml:"strip_prefix,omitempty"` // app only
	// Persist lists directories kept across deploys (relative to the route deploy root).
	Persist []string `yaml:"persist,omitempty"`
}

// NormalizeRoute fills defaults when the route is enabled.
func NormalizeRoute(r *SiteRoute) {
	if r == nil || !r.Enabled {
		return
	}
	r.Persist = NormalizePersistPaths(r.Persist)
	r.Handler = strings.ToLower(strings.TrimSpace(r.Handler))
	if r.Handler == "" {
		if strings.TrimSpace(r.Exec) != "" || r.Port != 0 || r.Runtime != nil {
			r.Handler = RouteHandlerApp
		} else {
			r.Handler = RouteHandlerStatic
		}
	}
	if strings.TrimSpace(r.Path) == "" {
		if r.Handler == RouteHandlerStatic {
			r.Path = "/"
		} else {
			r.Path = "/api"
		}
	}
	r.Path = normalizeRoutePath(r.Path)
	if strings.TrimSpace(r.Name) == "" {
		r.Name = RouteNameFromPath(r.Path)
	}
	r.Name = strings.ToLower(strings.TrimSpace(r.Name))
	if r.Handler == RouteHandlerStatic {
		if strings.TrimSpace(r.Dir) == "" {
			r.Dir = "public"
		}
		r.Exec = ""
		r.Port = 0
		r.Runtime = nil
		r.StripPrefix = false
		r.WebSocket = false
		return
	}
	NormalizeRuntime(r.Runtime)
	if strings.TrimSpace(r.Exec) == "" {
		if r.HasNodeRuntime() {
			r.Exec = "server.js"
		} else {
			r.Exec = "./server"
		}
	}
	r.Dir = ""
	r.SpaFallback = false
}

// UniqueRouteName returns base, or base-2, base-3, … when taken.
func UniqueRouteName(base string, taken func(name string) bool) string {
	base = strings.ToLower(strings.TrimSpace(base))
	if base == "" {
		base = "api"
	}
	if err := ValidateRouteName(base); err != nil {
		base = "api"
	}
	if taken == nil || !taken(base) {
		return base
	}
	for i := 2; i < 100; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if len(cand) > 32 {
			trim := 32 - len(fmt.Sprintf("-%d", i))
			if trim < 1 {
				trim = 1
			}
			cand = fmt.Sprintf("%s-%d", base[:trim], i)
			cand = strings.Trim(cand, "-")
		}
		if !taken(cand) {
			return cand
		}
	}
	return base
}

// RouteNameFromPath derives a filesystem-safe route name from a path prefix.
func RouteNameFromPath(path string) string {
	p := normalizeRoutePath(path)
	if p == "" || p == "/" {
		return "web"
	}
	p = strings.TrimPrefix(p, "/")
	p = strings.ToLower(p)
	var b strings.Builder
	for _, r := range p {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '/' || r == '_' || r == '-' || r == '.':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	for strings.Contains(out, "--") {
		out = strings.ReplaceAll(out, "--", "-")
	}
	if out == "" {
		return "api"
	}
	if len(out) > 32 {
		out = out[:32]
		out = strings.TrimRight(out, "-")
	}
	if !routeNameRE.MatchString(out) {
		return "api"
	}
	return out
}

// HasNodeRuntime reports whether the route uses a Node interpreter.
func (r *SiteRoute) HasNodeRuntime() bool {
	if r == nil || r.Runtime == nil {
		return false
	}
	NormalizeRuntime(r.Runtime)
	return r.Runtime.Kind == RuntimeKindNode
}

// RoutePathPrefixes returns unique path prefixes to match in Caddy.
func (r SiteRoute) RoutePathPrefixes() []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(p string) {
		p = normalizeRoutePath(p)
		if p == "" {
			return
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	add(r.Path)
	for _, p := range r.Paths {
		add(p)
	}
	if len(out) == 0 {
		if r.Handler == RouteHandlerStatic {
			out = []string{"/"}
		} else {
			out = []string{"/api"}
		}
	}
	return out
}

// CaddyPathMatchers expands each prefix into exact + wildcard matchers for Caddy.
func CaddyPathMatchers(prefixes []string) []string {
	var out []string
	seen := map[string]struct{}{}
	for _, p := range prefixes {
		p = normalizeRoutePath(p)
		if p == "" {
			continue
		}
		for _, m := range []string{p, strings.TrimSuffix(p, "/") + "/*"} {
			if p == "/" {
				m = "/*"
			}
			if _, ok := seen[m]; ok {
				continue
			}
			seen[m] = struct{}{}
			out = append(out, m)
		}
	}
	return out
}

func normalizeRoutePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	return p
}

// ValidateRoutePath checks a single path prefix.
func ValidateRoutePath(p string) error {
	p = normalizeRoutePath(p)
	if p == "" {
		return fmt.Errorf("empty path")
	}
	if strings.Contains(p, "..") {
		return fmt.Errorf("path must not contain ..")
	}
	if !routePathRE.MatchString(p) {
		return fmt.Errorf("invalid path %q", p)
	}
	return nil
}

// ValidateRouteName checks a route/deploy-target name.
func ValidateRouteName(name string) error {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return fmt.Errorf("empty name")
	}
	if !routeNameRE.MatchString(name) {
		return fmt.Errorf("invalid name %q", name)
	}
	return nil
}

// ValidateBackendID is an alias for ValidateRouteName (IPC unit ids).
func ValidateBackendID(id string) error { return ValidateRouteName(id) }

// ValidateBackendPath is an alias for ValidateRoutePath.
func ValidateBackendPath(p string) error { return ValidateRoutePath(p) }

// UniqueBackendID is an alias for UniqueRouteName.
func UniqueBackendID(base string, taken func(id string) bool) string {
	return UniqueRouteName(base, taken)
}

// BackendIDFromPrefix is an alias for RouteNameFromPath.
func BackendIDFromPrefix(prefix string) string { return RouteNameFromPath(prefix) }

// ValidateSiteRoute validates a single route when present/enabled.
func ValidateSiteRoute(siteType string, r *SiteRoute) error {
	if r == nil || !r.Enabled {
		return nil
	}
	if siteType != SiteTypeStatic {
		return fmt.Errorf("routes are only valid for type static")
	}
	NormalizeRoute(r)
	if err := ValidateRouteName(r.Name); err != nil {
		return fmt.Errorf("route.name: %w", err)
	}
	if err := ValidatePersistPaths(r.Persist); err != nil {
		return fmt.Errorf("route.persist: %w", err)
	}
	if r.Handler != RouteHandlerStatic && r.Handler != RouteHandlerApp {
		return fmt.Errorf("route.handler: invalid %q (want static or app)", r.Handler)
	}
	if err := ValidateRoutePath(r.Path); err != nil {
		return fmt.Errorf("route.path: %w", err)
	}
	for i, p := range r.Paths {
		if err := ValidateRoutePath(p); err != nil {
			return fmt.Errorf("route.paths[%d]: %w", i, err)
		}
	}
	if r.Handler == RouteHandlerStatic {
		dir := strings.TrimSpace(r.Dir)
		if dir == "" {
			return fmt.Errorf("route.dir is required for static handlers")
		}
		if strings.Contains(dir, "..") || strings.HasPrefix(dir, "/") {
			return fmt.Errorf("route.dir must be a relative path without ..")
		}
		return nil
	}
	if IsUpstreamRoute(*r) {
		if r.Port < RoutePortMin || r.Port > RoutePortMax {
			return fmt.Errorf("route.port %d out of range %d-%d (required for upstream)", r.Port, RoutePortMin, RoutePortMax)
		}
		if r.Runtime != nil {
			return fmt.Errorf("route.runtime is not valid for upstream proxies")
		}
		return nil
	}
	if strings.TrimSpace(r.Exec) == "" {
		return fmt.Errorf("route.exec is required for app handlers")
	}
	if strings.Contains(r.Exec, "..") {
		return fmt.Errorf("route.exec must not contain ..")
	}
	if err := ValidateBackendRuntime(r.Runtime); err != nil {
		return err
	}
	if r.Port != 0 && (r.Port < RoutePortMin || r.Port > RoutePortMax) {
		return fmt.Errorf("route.port %d out of range %d-%d", r.Port, RoutePortMin, RoutePortMax)
	}
	return nil
}

// IsUpstreamRoute reports whether the app route only reverse_proxies (no unit).
func IsUpstreamRoute(r SiteRoute) bool {
	return strings.EqualFold(strings.TrimSpace(r.Exec), RouteExecUpstream)
}

func pathOverlaps(a, b string) bool {
	a = normalizeRoutePath(a)
	b = normalizeRoutePath(b)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	if a == "/" || b == "/" {
		return true
	}
	if strings.HasPrefix(a+"/", b+"/") || strings.HasPrefix(b+"/", a+"/") {
		return true
	}
	return false
}

type claimedPath struct {
	path      string
	handler   string
	routeIdx  int
}

// pathsConflict reports whether two route path claims conflict.
// A static "/" catch-all may coexist with more specific paths; an app at "/" owns the host.
func pathsConflict(a, b claimedPath) bool {
	pa, pb := normalizeRoutePath(a.path), normalizeRoutePath(b.path)
	if pa == "" || pb == "" {
		return false
	}
	if pa == pb {
		return true
	}
	aRoot, bRoot := pa == "/", pb == "/"
	if aRoot || bRoot {
		if aRoot && a.handler == RouteHandlerStatic && !bRoot {
			return false
		}
		if bRoot && b.handler == RouteHandlerStatic && !aRoot {
			return false
		}
		// App (or anything) at "/" conflicts with every other path.
		return true
	}
	if strings.HasPrefix(pa+"/", pb+"/") || strings.HasPrefix(pb+"/", pa+"/") {
		return true
	}
	return false
}

// ValidateSiteRoutes validates the routes slice for a site.
func ValidateSiteRoutes(siteType string, routes []SiteRoute) error {
	if len(routes) == 0 {
		return nil
	}
	if siteType != SiteTypeStatic {
		return fmt.Errorf("routes are only valid for type static")
	}
	appCount := 0
	seenName := map[string]struct{}{}
	var claimed []claimedPath
	for i := range routes {
		r := &routes[i]
		if !r.Enabled {
			continue
		}
		if err := ValidateSiteRoute(siteType, r); err != nil {
			return fmt.Errorf("routes[%d]: %w", i, err)
		}
		if r.Handler == RouteHandlerApp {
			appCount++
		}
		name := strings.ToLower(strings.TrimSpace(r.Name))
		if _, ok := seenName[name]; ok {
			return fmt.Errorf("routes[%d]: duplicate name %q", i, name)
		}
		seenName[name] = struct{}{}
		prefs := r.RoutePathPrefixes()
		for _, p := range prefs {
			cur := claimedPath{path: p, handler: r.Handler, routeIdx: i}
			for _, c := range claimed {
				if pathsConflict(cur, c) {
					return fmt.Errorf("routes[%d]: path %q overlaps %q", i, p, c.path)
				}
			}
			claimed = append(claimed, cur)
		}
	}
	if appCount > MaxAppRoutes {
		return fmt.Errorf("at most %d app routes allowed", MaxAppRoutes)
	}
	return nil
}

// NormalizeSiteRoutes normalizes routes and ensures a static web catch-all when needed.
func NormalizeSiteRoutes(s *Site) {
	if s == nil {
		return
	}
	for i := range s.Routes {
		s.Routes[i].Enabled = true
		NormalizeRoute(&s.Routes[i])
	}
	if s.Type != SiteTypeStatic {
		return
	}
	ownsRoot := false
	for _, r := range s.Routes {
		if !r.Enabled {
			continue
		}
		for _, p := range r.RoutePathPrefixes() {
			if p == "/" {
				ownsRoot = true
				break
			}
		}
		if ownsRoot {
			break
		}
	}
	if !ownsRoot {
		dir := strings.TrimSpace(s.Root)
		if dir == "" {
			dir = "public"
		}
		s.Routes = append(s.Routes, SiteRoute{
			Name:    "web",
			Path:    "/",
			Handler: RouteHandlerStatic,
			Enabled: true,
			Dir:     dir,
		})
		NormalizeRoute(&s.Routes[len(s.Routes)-1])
	}
}

// FindRoute returns a route by name.
func (s Site) FindRoute(name string) (SiteRoute, int, bool) {
	want := strings.ToLower(strings.TrimSpace(name))
	for i, r := range s.Routes {
		if strings.ToLower(strings.TrimSpace(r.Name)) == want {
			return r, i, true
		}
	}
	return SiteRoute{}, -1, false
}

// EnabledRoutes returns enabled routes.
func (s Site) EnabledRoutes() []SiteRoute {
	var list []SiteRoute
	for _, r := range s.Routes {
		if r.Enabled {
			list = append(list, r)
		}
	}
	return list
}

// AppRoutes returns enabled app-handler routes (processes).
func (s Site) AppRoutes() []SiteRoute {
	var list []SiteRoute
	for _, r := range s.Routes {
		if !r.Enabled {
			continue
		}
		cp := r
		NormalizeRoute(&cp)
		if cp.Handler == RouteHandlerApp {
			list = append(list, cp)
		}
	}
	return list
}

// StaticRoutes returns enabled static-handler routes.
func (s Site) StaticRoutes() []SiteRoute {
	var list []SiteRoute
	for _, r := range s.Routes {
		if r.Enabled && r.Handler == RouteHandlerStatic {
			list = append(list, r)
		}
	}
	return list
}
