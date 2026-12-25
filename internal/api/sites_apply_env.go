package api

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/manifest"
	"github.com/weborpanel/webor/internal/providers/dbengine"
	"github.com/weborpanel/webor/internal/providers/mariadb"
	"github.com/weborpanel/webor/internal/providers/postgres"
	"github.com/weborpanel/webor/internal/providers/valkey"
)

func (s *Server) writeManifestEnv(cfg *config.Config, file *manifest.File) error {
	if file == nil || len(file.Env) == 0 {
		return nil
	}
	site, _, ok := cfg.FindSite(file.Site)
	if !ok {
		return fmt.Errorf("site not found")
	}
	owner := site
	if strings.TrimSpace(site.Parent) != "" {
		apex, err := cfg.UltimateApex(site.Name)
		if err != nil {
			return err
		}
		parent, _, ok := cfg.FindSite(apex)
		if !ok {
			return fmt.Errorf("parent site missing")
		}
		owner = parent
	}
	secrets, _, err := s.readEnvMap(file.Site)
	if err != nil {
		return err
	}
	values := map[string]string{}
	for key, ref := range file.Env {
		val, skip, err := s.resolveEnvRef(owner, ref, secrets)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if skip {
			continue
		}
		values[key] = val
	}
	if len(values) == 0 {
		return nil
	}
	return upsertEnvFile(s.secretPath(file.Site), values)
}

func (s *Server) resolveEnvRef(owner config.Site, ref string, secrets map[string]string) (string, bool, error) {
	ref = strings.TrimSpace(ref)
	switch {
	case strings.HasPrefix(ref, "${secret.") && strings.HasSuffix(ref, "}"):
		name := strings.TrimSuffix(strings.TrimPrefix(ref, "${secret."), "}")
		val, ok := secrets[name]
		if !ok || val == "" {
			return "", true, nil
		}
		return val, false, nil
	case ref == "${cache.url}":
		domain := owner.Name
		sec, err := valkey.ReadSecret(valkey.SecretPath(s.stateDir(), domain))
		if err != nil {
			return "", true, nil
		}
		return sec.URL(), false, nil
	case strings.HasPrefix(ref, "${db.") && strings.HasSuffix(ref, ".url}"):
		name := strings.TrimSuffix(strings.TrimPrefix(ref, "${db."), ".url}")
		db, ok := owner.FindDatabase(name)
		if !ok {
			return "", true, nil
		}
		url, err := s.databaseAppURL(owner.Name, db.ID, db.Engine)
		return url, false, err
	default:
		return "", false, fmt.Errorf("unsupported env ref")
	}
}

func (s *Server) databaseAppURL(domain, id, engine string) (string, error) {
	id = dbengine.NormalizeID(domain, id)
	switch engine {
	case dbengine.Postgres:
		return postgres.PeerURL(domain, id), nil
	case dbengine.MariaDB:
		return mariadb.PeerURL(domain, id), nil
	case dbengine.SQLite:
		return "sqlite://" + dbengine.SQLitePath(domain, id), nil
	default:
		return "", fmt.Errorf("unsupported engine %q", engine)
	}
}

func upsertEnvFile(path string, values map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	existing := map[string]string{}
	order := []string{}
	if data, err := os.ReadFile(path); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			trim := strings.TrimSpace(line)
			if trim == "" || strings.HasPrefix(trim, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok || k == "" {
				continue
			}
			if _, seen := existing[k]; !seen {
				order = append(order, k)
			}
			existing[k] = v
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	for k, v := range values {
		if _, seen := existing[k]; !seen {
			order = append(order, k)
		}
		existing[k] = v
	}
	var b strings.Builder
	for _, k := range order {
		fmt.Fprintf(&b, "%s=%s\n", k, existing[k])
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}
