package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/ipc"
	"github.com/weborpanel/webor/internal/secretfiles"
)

func (s *Server) mountSecretFileRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sites/{name}/secret-files", s.handleListSecretFiles)
	mux.HandleFunc("PUT /api/sites/{name}/secret-files/{file}", s.handlePutSecretFile)
	mux.HandleFunc("DELETE /api/sites/{name}/secret-files/{file}", s.handleDeleteSecretFile)
}

func (s *Server) handleListSecretFiles(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if !s.requireEnvAdmin(w, r, name) {
		return
	}
	site, ok, err := s.lookupSite(name)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	if config.IsProxyOnly(site) {
		s.writeJSON(w, 200, map[string]any{"ok": true, "files": []any{}, "proxy_only": true})
		return
	}
	files, err := secretfiles.List(s.stateDir(), name)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "files": files})
}

func (s *Server) handlePutSecretFile(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	file := strings.TrimSpace(r.PathValue("file"))
	if !s.requireEnvAdmin(w, r, name) {
		return
	}
	site, ok, err := s.lookupSite(name)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	if config.IsProxyOnly(site) {
		s.writeErr(w, 400, "this hostname has no process to read a secret file")
		return
	}
	if err := secretfiles.ValidName(file); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, secretfiles.MaxBytes+1)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		s.writeErr(w, 400, "file is too large or unreadable")
		return
	}
	envKey := strings.TrimSpace(r.URL.Query().Get("env"))
	auditArgs := map[string]any{"file": file}
	if envKey != "" {
		auditArgs["env"] = envKey
	}
	if err := secretfiles.Put(s.stateDir(), name, file, data); err != nil {
		s.auditSecret(r, "SecretFileUpload", name, auditArgs, err)
		s.writeErr(w, 400, err.Error())
		return
	}
	if err := s.materializeSecretFiles(name); err != nil {
		s.auditSecret(r, "SecretFileUpload", name, auditArgs, err)
		s.writeErr(w, 500, err.Error())
		return
	}
	path := secretfiles.RuntimePath(name, file)
	if envKey != "" {
		if err := s.writeEnvValue(name, envKey, path); err != nil {
			s.auditSecret(r, "SecretFileUpload", name, auditArgs, err)
			s.writeErr(w, envWriteStatus(err), err.Error())
			return
		}
	}
	s.auditSecret(r, "SecretFileUpload", name, auditArgs, nil)
	s.writeJSON(w, 200, map[string]any{"ok": true, "name": file, "path": path, "env": envKey})
}

func (s *Server) handleDeleteSecretFile(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	file := strings.TrimSpace(r.PathValue("file"))
	if !s.requireEnvAdmin(w, r, name) {
		return
	}
	site, ok, err := s.lookupSite(name)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if !ok {
		s.writeErr(w, 404, "site not found")
		return
	}
	if config.IsProxyOnly(site) {
		s.writeErr(w, 400, "this hostname has no process to read a secret file")
		return
	}
	if err := secretfiles.Remove(s.stateDir(), name, file); err != nil {
		if strings.Contains(err.Error(), "not found") {
			s.writeErr(w, 404, err.Error())
			return
		}
		s.writeErr(w, 400, err.Error())
		return
	}
	err = s.materializeSecretFiles(name)
	if err == nil {
		err = s.applySiteEnv(name)
	}
	s.auditSecret(r, "SecretFileDelete", name, map[string]any{"file": file}, err)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) lookupSite(name string) (config.Site, bool, error) {
	sitesMu.Lock()
	defer sitesMu.Unlock()
	cfg, err := s.loadOrEmptyConfig()
	if err != nil {
		return config.Site{}, false, err
	}
	site, _, ok := cfg.FindSite(name)
	return site, ok, nil
}

func (s *Server) materializeSecretFiles(domain string) error {
	if s.HelperSocket != "" {
		raw, err := json.Marshal(ipc.MaterializeSiteSecretFilesArgs{Domain: domain, StateDir: s.stateDir()})
		if err != nil {
			return err
		}
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{ID: "panel", Operation: ipc.OpMaterializeSiteSecretFiles, Args: raw})
		if err != nil {
			return err
		}
		if !resp.OK {
			return fmt.Errorf("%s", resp.Error)
		}
		return nil
	}
	return s.ops().MaterializeSiteSecretFiles(domain, s.stateDir())
}
