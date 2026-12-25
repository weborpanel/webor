package reconcile

import (
	"context"
	"testing"

	"github.com/weborpanel/webor/internal/config"
)

type stubFS struct {
	users   []string
	proxies []string
}

func (s *stubFS) CreateSiteUser(domain string) error {
	s.users = append(s.users, domain)
	return nil
}
func (s *stubFS) EnsureProxyTenant(domain string) error {
	s.proxies = append(s.proxies, domain)
	return nil
}
func (s *stubFS) WritePublicFile(domain, relPath string, data []byte) error { return nil }
func (s *stubFS) ReloadCaddy(ctx context.Context, configPath string) error  { return nil }

func TestApplyStaticSitesSkipsUserForProxyTenants(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: example.com
    type: static
    root: public
  - name: api.example.com
    parent: example.com
    type: static
    root: public
  - name: fern-valley.example.com
    parent: example.com
    managed_by: api.example.com
    type: static
    routes:
      - name: upstream
        path: /
        handler: app
        exec: upstream
        port: 20011
`))
	if err != nil {
		t.Fatal(err)
	}
	fs := &stubFS{}
	dir := t.TempDir()
	err = ApplyStaticSites(context.Background(), cfg, fs, StaticApplyOptions{
		CaddyConfigPath: dir + "/caddy.json",
		HTTPListen:      ":8080",
		DisableHTTPS:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range fs.users {
		if u == "fern-valley.example.com" {
			t.Fatalf("proxy tenant got CreateSiteUser: %v", fs.users)
		}
	}
	found := false
	for _, p := range fs.proxies {
		if p == "fern-valley.example.com" {
			found = true
		}
	}
	if !found {
		t.Fatalf("proxy tenant missing EnsureProxyTenant: users=%v proxies=%v", fs.users, fs.proxies)
	}
}
