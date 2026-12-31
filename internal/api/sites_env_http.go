package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/weborpanel/webor/internal/config"
)

var envKeyRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (s *Server) mountEnvRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sites/{name}/env", s.handleListEnv)
	mux.HandleFunc("PUT /api/sites/{name}/env", s.handlePutEnvBulk)
	mux.HandleFunc("GET /api/sites/{name}/env/{key}", s.handleRevealEnv)
	mux.HandleFunc("PUT /api/sites/{name}/env/{key}", s.handlePutEnv)
	mux.HandleFunc("DELETE /api/sites/{name}/env/{key}", s.handleDeleteEnv)
}

func (s *Server) requireEnvAdmin(w http.ResponseWriter, r *http.Request, site string) bool {
	if s.applyAuth(r, site) != applyAdmin {
		s.writeJSON(w, 401, map[string]any{"ok": false, "code": 3, "error": "not logged in"})
		return false
	}
	return true
}

func validEnvKey(key string) bool {
	return envKeyRE.MatchString(key)
}

func (s *Server) siteExists(name string) (bool, error) {
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		return false, err
	}
	_, _, ok := cfg.FindSite(name)
	return ok, nil
}

func (s *Server) readEnvMap(domain string) (map[string]string, []string, error) {
	data, err := os.ReadFile(s.secretPath(domain))
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}, nil, nil
		}
		return nil, nil, err
	}
	values := map[string]string{}
	var order []string
	for _, line := range strings.Split(string(data), "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || k == "" {
			continue
		}
		if _, seen := values[k]; !seen {
			order = append(order, k)
		}
		values[k] = v
	}
	return values, order, nil
}

func (s *Server) handleListEnv(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if !s.requireEnvAdmin(w, r, name) {
		return
	}
	ok, err := s.siteExists(name)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	_, order, err := s.readEnvMap(name)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	keys := make([]map[string]any, 0, len(order))
	for _, k := range order {
		keys = append(keys, map[string]any{"name": k, "set": true})
	}
	s.writeJSON(w, 200, map[string]any{
		"ok":       true,
		"keys":     keys,
		"injected": []string{"HOST", "PORT", "WBR_PORT"},
	})
}

func (s *Server) handleRevealEnv(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	key := strings.TrimSpace(r.PathValue("key"))
	if !s.requireEnvAdmin(w, r, name) {
		return
	}
	if !validEnvKey(key) {
		s.writeErr(w, 400, "invalid env key")
		return
	}
	sess := s.sessionOK(r)
	if sess == nil {
		s.writeErr(w, 403, "reveal secret values from the panel")
		return
	}
	if _, unlocked := s.stepUpUntil(sess.ID); !unlocked {
		method, _ := s.Account.StepUpMethod()
		s.writeJSON(w, 403, map[string]any{
			"ok": false, "code": "step_up_required", "method": method,
			"error": "confirm it's you to reveal secret values",
		})
		return
	}
	ok, err := s.siteExists(name)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	values, _, err := s.readEnvMap(name)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	val, found := values[key]
	if !found {
		s.writeErr(w, 404, "env key not found")
		return
	}
	s.auditSecret(r, "SecretReveal", name, map[string]any{"key": key}, nil)
	s.writeJSON(w, 200, map[string]any{"ok": true, "name": key, "value": val})
}

// auditSecret records a secret event by key or file name. Values never reach the log.
func (s *Server) auditSecret(r *http.Request, op, site string, args map[string]any, err error) {
	result := "ok"
	if err != nil {
		result = err.Error()
	}
	s.auditFS(r, op, site, args, result)
}

func (s *Server) handlePutEnvBulk(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if !s.requireEnvAdmin(w, r, name) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, envPasteMaxBytes+4096)
	var body struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			s.writeErr(w, 400, "paste is larger than 64 KiB")
			return
		}
		s.writeErr(w, 400, "invalid json")
		return
	}
	entries, err := parseEnvPaste(body.Content)
	if err != nil {
		s.writeErr(w, envWriteStatus(err), err.Error())
		return
	}
	ok, err := s.siteExists(name)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	values := make(map[string]string, len(entries))
	keys := make([]string, 0, len(entries))
	for _, e := range entries {
		values[e.Key] = e.Value
		keys = append(keys, e.Key)
	}
	if err := upsertEnvFile(s.secretPath(name), values); err != nil {
		s.auditEnvPaste(r, name, keys, err)
		s.writeErr(w, 500, err.Error())
		return
	}
	err = s.applySiteEnv(name)
	s.auditEnvPaste(r, name, keys, err)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "keys": keys})
}

func (s *Server) auditEnvPaste(r *http.Request, site string, keys []string, err error) {
	for _, key := range keys {
		s.auditSecret(r, "SecretSet", site, map[string]any{"key": key}, err)
	}
}

func (s *Server) handlePutEnv(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	key := strings.TrimSpace(r.PathValue("key"))
	if !s.requireEnvAdmin(w, r, name) {
		return
	}
	var body struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, 400, "invalid json")
		return
	}
	err := s.writeEnvValue(name, key, body.Value)
	s.auditSecret(r, "SecretSet", name, map[string]any{"key": key}, err)
	if err != nil {
		s.writeErr(w, envWriteStatus(err), err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "name": key})
}

func (s *Server) handleDeleteEnv(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	key := strings.TrimSpace(r.PathValue("key"))
	if !s.requireEnvAdmin(w, r, name) {
		return
	}
	if !validEnvKey(key) {
		s.writeErr(w, 400, "invalid env key")
		return
	}
	ok, err := s.siteExists(name)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	values, order, err := s.readEnvMap(name)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if _, found := values[key]; !found {
		s.writeErr(w, 404, "env key not found")
		return
	}
	next := map[string]string{}
	for _, k := range order {
		if k == key {
			continue
		}
		next[k] = values[k]
	}
	if err := writeEnvFile(s.secretPath(name), orderWithout(order, key), next); err != nil {
		s.auditSecret(r, "SecretDelete", name, map[string]any{"key": key}, err)
		s.writeErr(w, 500, err.Error())
		return
	}
	err = s.applySiteEnv(name)
	s.auditSecret(r, "SecretDelete", name, map[string]any{"key": key}, err)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) writeEnvValue(domain, key, value string) error {
	if !validEnvKey(key) {
		return errEnv("invalid env key")
	}
	if value == "" || strings.ContainsAny(value, "\r\n") {
		return errEnv("value is required")
	}
	ok, err := s.siteExists(domain)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("site not found")
	}
	if err := upsertEnvFile(s.secretPath(domain), map[string]string{key: value}); err != nil {
		return err
	}
	return s.applySiteEnv(domain)
}

type envError string

func (e envError) Error() string { return string(e) }

func errEnv(msg string) error { return envError(msg) }

func envWriteStatus(err error) int {
	if _, ok := err.(envError); ok {
		return 400
	}
	if strings.Contains(err.Error(), "site not found") {
		return 404
	}
	return 500
}

func orderWithout(order []string, drop string) []string {
	out := make([]string, 0, len(order))
	for _, k := range order {
		if k != drop {
			out = append(out, k)
		}
	}
	return out
}

func writeEnvFile(path string, order []string, values map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var b strings.Builder
	for _, k := range order {
		fmt.Fprintf(&b, "%s=%s\n", k, values[k])
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

func (s *Server) applySiteEnv(siteName string) error {
	sitesMu.Lock()
	defer sitesMu.Unlock()
	cfg, err := s.loadOrEmptyConfig()
	if err != nil {
		return err
	}
	_, idx, ok := cfg.FindSite(siteName)
	if !ok {
		return fmt.Errorf("site not found")
	}
	cfg.Sites[idx].EnvFile = s.secretPath(siteName)
	if err := config.Save(s.configPath(), cfg); err != nil {
		return err
	}
	site := cfg.Sites[idx]
	var first error
	note := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	for _, route := range site.AppRoutes() {
		_, err := s.ensureHTTPBackend(site, route)
		note(err)
		if err == nil && s.httpBackendActive(site.Name, route.Name) {
			note(s.restartHTTPBackend(site.Name, route.Name))
		}
	}
	for _, job := range site.Jobs {
		st, _ := s.jobStatus(site.Name, job.Name)
		active := st != nil && st.Active
		note(s.installJob(site, job, active))
		if active {
			note(s.restartJob(site.Name, job.Name))
		}
	}
	for _, c := range site.Cron {
		note(s.installCronJob(site, c))
	}
	if s.HelperSocket != "" {
		return first
	}
	return nil
}

func (s *Server) reloadSiteEnvProcesses(site config.Site) {
	for _, route := range site.AppRoutes() {
		if s.httpBackendActive(site.Name, route.Name) {
			_ = s.restartHTTPBackend(site.Name, route.Name)
		}
	}
	for _, job := range site.Jobs {
		st, _ := s.jobStatus(site.Name, job.Name)
		if st != nil && st.Active {
			_ = s.restartJob(site.Name, job.Name)
		}
	}
}
