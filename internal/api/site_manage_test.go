package api

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/weborpanel/webor/internal/auth"
	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/sitemanage"
)

func TestSiteManageManagedByAndZone(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	stateDir := filepath.Join(dir, "state")
	caddyPath := filepath.Join(dir, "caddy.json")
	sock := filepath.Join(dir, "site-manage.sock")

	raw := []byte(`
version: 1
panel:
  port: 0
sites:
  - name: example.com
    type: static
    root: public
  - name: backoffice.example.com
    parent: example.com
    type: static
    root: public
  - name: api.example.com
    parent: example.com
    type: static
    root: public
    routes:
      - name: api
        path: /api
        handler: app
        exec: server.js
        port: 20017
        websocket: true
  - name: dev.example.com
    parent: example.com
    zone: true
    type: static
    root: public
  - name: api.dev.example.com
    parent: dev.example.com
    type: static
    root: public
    routes:
      - name: api
        path: /api
        handler: app
        exec: server.js
        port: 20018
`)
	if err := os.WriteFile(cfgPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := config.OpenDB(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	srv := &Server{
		Account:         &auth.Account{DB: db},
		ConfigPath:      cfgPath,
		CaddyConfigPath: caddyPath,
		HTTPListen:      ":8080",
		DisableHTTPS:    true,
		StateDir:        stateDir,
		HelperSocket:    "",
	}

	ms, err := srv.StartSiteManage(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ms.Close() })

	// Manager cannot touch unmarked sibling.
	resp := srv.handleSiteManage("api.example.com", "wbr_api_example_com", sitemanage.Request{
		V:    1,
		Op:   sitemanage.OpSetMaintenance,
		Args: json.RawMessage(`{"site":"backoffice.example.com","enabled":true}`),
	})
	if resp.OK {
		t.Fatalf("expected deny backoffice: %+v", resp)
	}

	// Manager creates tenant under apex.
	resp = srv.handleSiteManage("api.example.com", "wbr_api_example_com", sitemanage.Request{
		V:    1,
		Op:   sitemanage.OpAddSubdomain,
		Args: json.RawMessage(`{"name":"bakingo"}`),
	})
	if !resp.OK {
		t.Fatalf("AddSubdomain: %+v", resp)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	tenant, _, ok := cfg.FindSite("bakingo.example.com")
	if !ok || tenant.Parent != "example.com" || tenant.ManagedBy != "api.example.com" || tenant.Zone {
		t.Fatalf("tenant: %+v", tenant)
	}
	if tenant.Root != "public" || len(tenant.AppRoutes()) != 0 {
		t.Fatalf("default serve=static tenant: %+v", tenant)
	}
	if tenant.HTTPS {
		t.Fatal("lab mode must not mark a new subdomain https")
	}

	// Production panel: new subdomains start with HTTPS off so DNS can catch up.
	srv.DisableHTTPS = false
	resp = srv.handleSiteManage("api.example.com", "wbr_api_example_com", sitemanage.Request{
		V:    1,
		Op:   sitemanage.OpAddSubdomain,
		Args: json.RawMessage(`{"name":"cakes"}`),
	})
	if !resp.OK || resp.Result["https"] != false {
		t.Fatalf("https default: %+v", resp)
	}
	cfg, err = config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cakes, _, ok := cfg.FindSite("cakes.example.com")
	if !ok || cakes.HTTPS {
		t.Fatalf("cakes https: %+v", cakes)
	}
	resp = srv.handleSiteManage("api.example.com", "wbr_api_example_com", sitemanage.Request{
		V:    1,
		Op:   sitemanage.OpSetHTTPS,
		Args: json.RawMessage(`{"site":"cakes.example.com","enabled":false}`),
	})
	if resp.OK || !strings.Contains(resp.Error, "panel") {
		t.Fatalf("SDK disable HTTPS: %+v", resp)
	}
	resp = srv.handleSiteManage("api.example.com", "wbr_api_example_com", sitemanage.Request{
		V:    1,
		Op:   "TailLogs",
		Args: json.RawMessage(`{"site":"cakes.example.com","file":"access.log"}`),
	})
	if resp.OK || !strings.Contains(resp.Error, "unknown op") {
		t.Fatalf("SDK logs: %+v", resp)
	}
	resp = srv.handleSiteManage("api.example.com", "wbr_api_example_com", sitemanage.Request{
		V:    1,
		Op:   sitemanage.OpSetEnabled,
		Args: json.RawMessage(`{"site":"cakes.example.com","enabled":false,"route":"upstream"}`),
	})
	if resp.OK || !strings.Contains(resp.Error, "panel") {
		t.Fatalf("SDK route toggle: %+v", resp)
	}
	resp = srv.handleSiteManage("api.example.com", "wbr_api_example_com", sitemanage.Request{
		V:    1,
		Op:   "CronEnable",
		Args: json.RawMessage(`{"site":"cakes.example.com","job":"nightly"}`),
	})
	if resp.OK || !strings.Contains(resp.Error, "unknown op") {
		t.Fatalf("SDK cron: %+v", resp)
	}
	resp = srv.handleSiteManage("api.example.com", "wbr_api_example_com", sitemanage.Request{
		V:    1,
		Op:   "ProcessStart",
		Args: json.RawMessage(`{"site":"cakes.example.com","job":"web"}`),
	})
	if resp.OK || !strings.Contains(resp.Error, "unknown op") {
		t.Fatalf("SDK process: %+v", resp)
	}
	resp = srv.handleSiteManage("api.example.com", "wbr_api_example_com", sitemanage.Request{
		V:    1,
		Op:   "SetSecret",
		Args: json.RawMessage(`{"site":"cakes.example.com","key":"APP_TOKEN","value":"x"}`),
	})
	if resp.OK || !strings.Contains(resp.Error, "unknown op") {
		t.Fatalf("SDK secret: %+v", resp)
	}
	srv.DisableHTTPS = true

	// Proxy tenant: whole host → manager API port, no local unit.
	resp = srv.handleSiteManage("api.example.com", "wbr_api_example_com", sitemanage.Request{
		V:    1,
		Op:   sitemanage.OpAddSubdomain,
		Args: json.RawMessage(`{"name":"shop","serve":"proxy"}`),
	})
	if !resp.OK {
		t.Fatalf("AddSubdomain proxy: %+v", resp)
	}
	cfg, err = config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	shop, _, ok := cfg.FindSite("shop.example.com")
	if !ok || shop.ManagedBy != "api.example.com" {
		t.Fatalf("shop tenant: %+v", shop)
	}
	apps := shop.AppRoutes()
	if len(apps) != 1 || apps[0].Path != "/" || apps[0].Port != 20017 || !config.IsUpstreamRoute(apps[0]) {
		t.Fatalf("proxy route: %+v", apps)
	}

	// Manager can maintenance its tenant.
	resp = srv.handleSiteManage("api.example.com", "wbr_api_example_com", sitemanage.Request{
		V:    1,
		Op:   sitemanage.OpSetMaintenance,
		Args: json.RawMessage(`{"site":"bakingo.example.com","enabled":true,"message":"up"}`),
	})
	if !resp.OK {
		t.Fatalf("SetMaintenance tenant: %+v", resp)
	}

	// Zone manager creates under zone root.
	resp = srv.handleSiteManage("api.dev.example.com", "wbr_api_dev_example_com", sitemanage.Request{
		V:    1,
		Op:   sitemanage.OpAddSubdomain,
		Args: json.RawMessage(`{"name":"sweetbites"}`),
	})
	if !resp.OK {
		t.Fatalf("zone AddSubdomain: %+v", resp)
	}
	cfg, err = config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	zt, _, ok := cfg.FindSite("sweetbites.dev.example.com")
	if !ok || zt.Parent != "dev.example.com" || zt.ManagedBy != "api.dev.example.com" {
		t.Fatalf("zone tenant: %+v", zt)
	}

	// List from manager only shows its tenants.
	resp = srv.handleSiteManage("api.example.com", "wbr_api_example_com", sitemanage.Request{
		V:  1,
		Op: sitemanage.OpListSubdomains,
	})
	if !resp.OK {
		t.Fatalf("ListSubdomains: %+v", resp)
	}
	found := false
	switch subs := resp.Result["subdomains"].(type) {
	case []string:
		for _, s := range subs {
			if s == "bakingo.example.com" {
				found = true
			}
			if s == "backoffice.example.com" {
				t.Fatal("list must not include unmarked sibling")
			}
		}
	case []any:
		for _, s := range subs {
			if s == "bakingo.example.com" {
				found = true
			}
			if s == "backoffice.example.com" {
				t.Fatal("list must not include unmarked sibling")
			}
		}
	default:
		t.Fatalf("unexpected subdomains type %T: %+v", resp.Result["subdomains"], resp.Result)
	}
	if !found {
		t.Fatalf("list missing bakingo: %+v", resp.Result)
	}

	// SDK cannot set zone via AddSubdomain (zone always false on create).
	if tenant.Zone {
		t.Fatal("SDK must not create zones")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, err := net.Dial("unix", sock)
		if err == nil {
			_ = c.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("socket not accepting")
}

func TestSiteManageProxyTargetsAndLifecycle(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	stateDir := filepath.Join(dir, "state")
	caddyPath := filepath.Join(dir, "caddy.json")

	raw := []byte(`
version: 1
panel:
  port: 0
sites:
  - name: staydino.com
    type: static
    root: public
  - name: newdev.staydino.com
    parent: staydino.com
    zone: true
    type: static
    root: public
  - name: api.newdev.staydino.com
    parent: newdev.staydino.com
    type: static
    root: public
    routes:
      - name: web
        path: /
        handler: app
        exec: ./api
        port: 20010
    site_manage:
      proxy_targets:
        - guest.newdev.staydino.com
  - name: guest.newdev.staydino.com
    parent: newdev.staydino.com
    type: static
    root: public
    routes:
      - name: web
        path: /
        handler: app
        exec: build/index.js
        port: 20011
  - name: app.newdev.staydino.com
    parent: newdev.staydino.com
    type: static
    root: public
    routes:
      - name: web
        path: /
        handler: app
        exec: build/index.js
        port: 20012
`)
	if err := os.WriteFile(cfgPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := config.OpenDB(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	srv := &Server{
		Account:         &auth.Account{DB: db},
		ConfigPath:      cfgPath,
		CaddyConfigPath: caddyPath,
		HTTPListen:      ":8080",
		DisableHTTPS:    true,
		StateDir:        stateDir,
	}

	resp := srv.handleSiteManage("api.newdev.staydino.com", "wbr_api", sitemanage.Request{
		V:    1,
		Op:   sitemanage.OpAddSubdomain,
		Args: json.RawMessage(`{"name":"fern-valley","serve":"proxy","upstream_site":"guest.newdev.staydino.com"}`),
	})
	if !resp.OK {
		t.Fatalf("granted guest target: %+v", resp)
	}
	if resp.Result["upstream_port"] != float64(20011) && resp.Result["upstream_port"] != 20011 {
		t.Fatalf("upstream port: %+v", resp.Result)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	hotel, _, ok := cfg.FindSite("fern-valley.newdev.staydino.com")
	if !ok || hotel.ManagedBy != "api.newdev.staydino.com" || !config.IsProxyOnly(hotel) {
		t.Fatalf("hotel tenant: %+v", hotel)
	}
	apps := hotel.AppRoutes()
	if len(apps) != 1 || apps[0].Port != 20011 {
		t.Fatalf("guest port: %+v", apps)
	}

	resp = srv.handleSiteManage("api.newdev.staydino.com", "wbr_api", sitemanage.Request{
		V:    1,
		Op:   sitemanage.OpAddSubdomain,
		Args: json.RawMessage(`{"name":"other-hotel","serve":"proxy","upstream_site":"app.newdev.staydino.com"}`),
	})
	if resp.OK || !strings.Contains(resp.Error, "not allowed") {
		t.Fatalf("unlisted dashboard target: %+v", resp)
	}

	resp = srv.handleSiteManage("api.newdev.staydino.com", "wbr_api", sitemanage.Request{
		V:    1,
		Op:   sitemanage.OpAddSubdomain,
		Args: json.RawMessage(`{"name":"admin"}`),
	})
	if resp.OK || !strings.Contains(resp.Error, "reserved") {
		t.Fatalf("reserved admin: %+v", resp)
	}

	longA := "abcdefghijklmnopqrstuvwxyz1"
	longB := "abcdefghijklmnopqrstuvwxyz2"
	for _, name := range []string{longA, longB} {
		resp = srv.handleSiteManage("api.newdev.staydino.com", "wbr_api", sitemanage.Request{
			V:    1,
			Op:   sitemanage.OpAddSubdomain,
			Args: json.RawMessage(`{"name":"` + name + `","serve":"proxy","upstream_site":"guest.newdev.staydino.com"}`),
		})
		if !resp.OK {
			t.Fatalf("long slug %s: %+v", name, resp)
		}
	}
	cfg, err = config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := cfg.FindSite(longA + ".newdev.staydino.com"); !ok {
		t.Fatal("missing long slug A")
	}
	if _, _, ok := cfg.FindSite(longB + ".newdev.staydino.com"); !ok {
		t.Fatal("missing long slug B")
	}

	resp = srv.handleSiteManage("api.newdev.staydino.com", "wbr_api", sitemanage.Request{
		V:    1,
		Op:   sitemanage.OpRemoveSubdomain,
		Args: json.RawMessage(`{"name":"fern-valley"}`),
	})
	if !resp.OK {
		t.Fatalf("RemoveSubdomain: %+v", resp)
	}
	cfg, err = config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := cfg.FindSite("fern-valley.newdev.staydino.com"); ok {
		t.Fatal("removed host still in config")
	}

	rawJSON, err := os.ReadFile(caddyPath)
	if err == nil && strings.Contains(string(rawJSON), "fern-valley.newdev.staydino.com") {
		t.Fatal("caddy still matches removed host")
	}
}

func TestPutSiteZone(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(`
version: 1
panel:
  port: 0
sites:
  - name: example.com
    type: static
    root: public
  - name: staging.example.com
    parent: example.com
    type: static
    root: public
`), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := config.OpenDB(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	srv := &Server{Account: &auth.Account{DB: db}, ConfigPath: cfgPath}

	// Enable zone via handler internals (auth bypassed by calling after login would be heavier).
	sitesMu.Lock()
	cfg, err := srv.loadOrEmptyConfig()
	if err != nil {
		sitesMu.Unlock()
		t.Fatal(err)
	}
	_, idx, ok := cfg.FindSite("staging.example.com")
	if !ok {
		sitesMu.Unlock()
		t.Fatal("missing site")
	}
	cfg.Sites[idx].Zone = true
	if err := cfg.Validate(); err != nil {
		sitesMu.Unlock()
		t.Fatal(err)
	}
	if err := config.Save(cfgPath, cfg); err != nil {
		sitesMu.Unlock()
		t.Fatal(err)
	}
	sitesMu.Unlock()

	cfg, err = config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	st, _, _ := cfg.FindSite("staging.example.com")
	if !st.Zone {
		t.Fatal("zone not persisted")
	}
}
