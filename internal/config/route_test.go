package config_test

import (
	"strings"
	"testing"

	"github.com/weborpanel/webor/internal/config"
)

func TestValidateRoutePath(t *testing.T) {
	if err := config.ValidateRoutePath("/api"); err != nil {
		t.Fatal(err)
	}
	if err := config.ValidateRoutePath("/"); err != nil {
		t.Fatal(err)
	}
	if err := config.ValidateRoutePath("/../etc"); err == nil {
		t.Fatal("expected error for ..")
	}
}

func TestParseRoutesStaticAndAPI(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: example.com
    type: static
    root: public
    routes:
      - name: api
        handler: app
        path: /api
        paths: [/ws]
        websocket: true
        exec: ./bin/server
        port: 20017
`))
	if err != nil {
		t.Fatal(err)
	}
	site := cfg.Sites[0]
	if len(site.Routes) != 2 {
		t.Fatalf("routes=%d want 2 (api + injected web)", len(site.Routes))
	}
	api, _, ok := site.FindRoute("api")
	if !ok || api.Port != 20017 || !api.WebSocket || api.Handler != config.RouteHandlerApp {
		t.Fatalf("%+v", api)
	}
	prefs := api.RoutePathPrefixes()
	if len(prefs) != 2 || prefs[0] != "/api" || prefs[1] != "/ws" {
		t.Fatalf("%v", prefs)
	}
	web, _, ok := site.FindRoute("web")
	if !ok || web.Handler != config.RouteHandlerStatic || web.Path != "/" {
		t.Fatalf("web route: %+v", web)
	}
}

func TestParseMultipleAppRoutes(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: example.com
    type: static
    root: public
    routes:
      - name: api
        handler: app
        path: /api
        exec: server.js
        port: 20001
        runtime:
          kind: node
          version: "22"
      - name: ssr
        handler: app
        path: /ssr
        exec: ./server
        port: 20002
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sites[0].AppRoutes()) != 2 {
		t.Fatalf("app routes=%d", len(cfg.Sites[0].AppRoutes()))
	}
}

func TestRoutesOnlyOnStatic(t *testing.T) {
	_, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: app.example.com
    type: app
    exec: ./bin/server
    routes:
      - name: api
        handler: app
        path: /api
        exec: ./server
        port: 20001
`))
	if err == nil || !strings.Contains(err.Error(), "static") {
		t.Fatalf("want static-only error, got %v", err)
	}
}

func TestDuplicateRoutePorts(t *testing.T) {
	_, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: a.example.com
    type: static
    routes:
      - handler: app
        path: /api
        exec: ./server
        port: 20010
  - name: b.example.com
    type: static
    routes:
      - handler: app
        path: /api
        exec: ./server
        port: 20010
`))
	if err == nil || !strings.Contains(err.Error(), "already used") {
		t.Fatalf("want duplicate port error, got %v", err)
	}
}

func TestOverlappingAppPaths(t *testing.T) {
	_, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: example.com
    type: static
    routes:
      - name: a
        handler: app
        path: /api
        exec: ./server
        port: 20001
      - name: b
        handler: app
        path: /api/v2
        exec: ./server
        port: 20002
`))
	if err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("want overlap error, got %v", err)
	}
}

func TestSSRWholeHostSkipsStaticWeb(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: example.com
    type: static
    routes:
      - name: web
        handler: app
        path: /
        exec: ./server
        port: 20003
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sites[0].Routes) != 1 {
		t.Fatalf("routes=%d want 1", len(cfg.Sites[0].Routes))
	}
	if cfg.Sites[0].Routes[0].Name != "web" || cfg.Sites[0].Routes[0].Handler != config.RouteHandlerApp {
		t.Fatalf("%+v", cfg.Sites[0].Routes[0])
	}
}

func TestRouteNodeRuntime(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: example.com
    type: static
    routes:
      - name: api
        handler: app
        path: /api
        exec: server.js
        port: 20019
        runtime:
          kind: node
          version: "22"
`))
	if err != nil {
		t.Fatal(err)
	}
	r, _, _ := cfg.Sites[0].FindRoute("api")
	if !r.HasNodeRuntime() || r.Runtime.Version != "22" {
		t.Fatalf("%+v", r)
	}
}

func TestRouteNodeRuntimeRejectsRelativeCommand(t *testing.T) {
	err := config.ValidateSiteRoute(config.SiteTypeStatic, &config.SiteRoute{
		Enabled: true,
		Handler: config.RouteHandlerApp,
		Path:    "/api",
		Exec:    "server.js",
		Port:    20020,
		Runtime: &config.SiteRuntime{Kind: "node", Command: "relative/node"},
	})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestRouteNameFromPath(t *testing.T) {
	if got := config.RouteNameFromPath("/back-api"); got != "back-api" {
		t.Fatalf("got %q", got)
	}
	if got := config.RouteNameFromPath("/"); got != "web" {
		t.Fatalf("got %q", got)
	}
	if got := config.RouteNameFromPath("/api"); got != "api" {
		t.Fatalf("got %q", got)
	}
}

func TestUniqueRouteName(t *testing.T) {
	taken := map[string]bool{"api": true, "api-2": true}
	got := config.UniqueRouteName("api", func(id string) bool { return taken[id] })
	if got != "api-3" {
		t.Fatalf("got %q", got)
	}
	got = config.UniqueRouteName("ssr", func(id string) bool { return taken[id] })
	if got != "ssr" {
		t.Fatalf("got %q", got)
	}
}

func TestCaddyPathMatchers(t *testing.T) {
	m := config.CaddyPathMatchers([]string{"/api", "/ws"})
	joined := strings.Join(m, ",")
	for _, want := range []string{"/api", "/api/*", "/ws", "/ws/*"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, m)
		}
	}
}
