package caddy_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/providers/caddy"
	"github.com/weborpanel/webor/internal/sites"
)

func TestRenderStaticSkipsApps(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: example.com
    aliases: [www.example.com]
    type: static
    root: public
  - name: api.example.com
    type: app
    exec: ./bin/server
`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := caddy.RenderStatic(cfg, caddy.RenderOptions{DisableHTTPS: true, HTTPListen: ":8080"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, "/srv/sites/example.com/public") {
		t.Fatalf("missing file root: %s", s)
	}
	if !strings.Contains(s, "www.example.com") {
		t.Fatal("missing alias host")
	}
	if strings.Contains(s, "api.example.com") {
		t.Fatal("app site should be skipped by RenderStatic")
	}
	if !strings.Contains(s, `"disable": true`) && !strings.Contains(s, `"disable":true`) {
		t.Fatalf("expected automatic_https disabled: %s", s)
	}
}

func TestRenderStaticWithHTTPBackend(t *testing.T) {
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
	raw, err := caddy.Render(cfg, caddy.RenderOptions{DisableHTTPS: true, HTTPListen: ":8080"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, "127.0.0.1:20017") {
		t.Fatalf("missing dial: %s", s)
	}
	if !strings.Contains(s, "/api") || !strings.Contains(s, "/ws") {
		t.Fatalf("missing path matchers: %s", s)
	}
	if !strings.Contains(s, `"flush_interval": -1`) && !strings.Contains(s, `"flush_interval":-1`) {
		t.Fatalf("expected websocket flush_interval: %s", s)
	}
	if !strings.Contains(s, "/srv/sites/example.com/public") {
		t.Fatalf("missing file_server root: %s", s)
	}
}

func TestRenderStaticSpaFallback(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: spa.example.com
    type: static
    root: public
    routes:
      - name: web
        handler: static
        path: /
        dir: public
        spa_fallback: true
`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := caddy.Render(cfg, caddy.RenderOptions{DisableHTTPS: true, HTTPListen: ":8080"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, `"try_files"`) {
		t.Fatalf("missing try_files matcher: %s", s)
	}
	if !strings.Contains(s, "/index.html") {
		t.Fatalf("missing index.html fallback: %s", s)
	}
	if !strings.Contains(s, `"handler": "rewrite"`) || !strings.Contains(s, "{http.matchers.file.relative}") {
		t.Fatalf("missing rewrite to matched file: %s", s)
	}
	if strings.Contains(s, `"handler": "try_files"`) {
		t.Fatalf("try_files must be a file matcher, not a handler: %s", s)
	}
	if !strings.Contains(s, "/srv/sites/spa.example.com/public") {
		t.Fatalf("missing file root: %s", s)
	}
}

func TestRenderStaticBackendWholeHost(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: api.example.com
    parent: example.com
    type: static
    root: public
    routes:
      - name: web
        handler: app
        path: /
        websocket: true
        exec: ./bin/server
        port: 20018
  - name: example.com
    type: static
    root: public
`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := caddy.Render(cfg, caddy.RenderOptions{DisableHTTPS: true, HTTPListen: ":8080"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, "127.0.0.1:20018") {
		t.Fatalf("missing dial: %s", s)
	}
	if strings.Contains(s, "/srv/sites/api.example.com/public") {
		t.Fatalf("whole-host backend should skip file_server: %s", s)
	}
	if !strings.Contains(s, "/srv/sites/example.com/public") {
		t.Fatalf("parent static file_server missing: %s", s)
	}
}

func TestRenderPanelDomainOnly(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  domain: panel.example.com
  port: 21215
sites: []
`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := caddy.Render(cfg, caddy.RenderOptions{DisableHTTPS: true, HTTPListen: ":8080"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, "panel.example.com") {
		t.Fatalf("missing panel host: %s", s)
	}
	if !strings.Contains(s, "127.0.0.1:21215") {
		t.Fatalf("missing panel dial: %s", s)
	}
}

func TestRenderPanelDomainWithSite(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  domain: cp.example.com
  port: 0
sites:
  - name: example.com
    type: static
    root: public
`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := caddy.Render(cfg, caddy.RenderOptions{
		DisableHTTPS:  true,
		HTTPListen:    ":8080",
		PanelUpstream: "127.0.0.1:30964",
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, "cp.example.com") || !strings.Contains(s, "127.0.0.1:30964") {
		t.Fatalf("missing panel route: %s", s)
	}
	if !strings.Contains(s, "/srv/sites/example.com/public") {
		t.Fatalf("missing site: %s", s)
	}
}

func TestRenderRejectsPanelDomainCollision(t *testing.T) {
	_, err := config.Parse([]byte(`
version: 1
panel:
  domain: example.com
  port: 21215
sites:
  - name: example.com
    type: static
    root: public
`))
	if err == nil {
		t.Fatal("expected panel.domain collision with site")
	}
}

func TestPanelDial(t *testing.T) {
	d, err := caddy.PanelDial("0.0.0.0:21215", 0)
	if err != nil || d != "127.0.0.1:21215" {
		t.Fatalf("got %q %v", d, err)
	}
	d, err = caddy.PanelDial(":8787", 0)
	if err != nil || d != "127.0.0.1:8787" {
		t.Fatalf("got %q %v", d, err)
	}
	d, err = caddy.PanelDial("", 30964)
	if err != nil || d != "127.0.0.1:30964" {
		t.Fatalf("got %q %v", d, err)
	}
}

func TestRenderIncludesAppUnixProxy(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: example.com
    type: static
    root: public
  - name: app.example.com
    type: app
    exec: ./bin/server
    socket_activation: true
`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := caddy.Render(cfg, caddy.RenderOptions{DisableHTTPS: true, HTTPListen: ":8080"})
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, "/srv/sites/example.com/public") {
		t.Fatalf("missing static root: %s", s)
	}
	wantDial := "unix/" + sites.AppSocket("app.example.com")
	if !strings.Contains(s, wantDial) {
		t.Fatalf("missing unix dial %q in %s", wantDial, s)
	}
	if !strings.Contains(s, "reverse_proxy") {
		t.Fatal("missing reverse_proxy handler")
	}
	if !strings.Contains(s, "app.example.com") {
		t.Fatal("missing app host")
	}
	if !strings.Contains(s, "/srv/sites/example.com/logs/access.log") {
		t.Fatalf("missing static access log path: %s", s)
	}
	if !strings.Contains(s, "/srv/sites/app.example.com/logs/access.log") {
		t.Fatalf("missing app access log path: %s", s)
	}
	if !strings.Contains(s, `"roll": false`) {
		t.Fatal("access log file writer should disable Caddy rolling")
	}
	if !strings.Contains(s, `"logging"`) {
		t.Fatal("missing top-level logging block")
	}
}

func TestRenderErrorPages(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  domain: cp.example.com
  port: 0
sites:
  - name: example.com
    aliases: [www.example.com]
    type: static
    root: public
    routes:
      - name: api
        handler: app
        path: /api
        exec: ./bin/server
        port: 20021
  - name: app.example.com
    type: app
    exec: ./bin/server
  - name: box.example.com
    type: container
  - name: api.example.com
    parent: example.com
    type: static
    routes:
      - name: web
        handler: app
        path: /
        exec: ./bin/server
        port: 20022
`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := caddy.Render(cfg, caddy.RenderOptions{
		DisableHTTPS:  true,
		HTTPListen:    ":8080",
		PanelUpstream: "127.0.0.1:30964",
	})
	if err != nil {
		t.Fatal(err)
	}
	routes := errorRoutes(t, raw)
	if len(routes) == 0 {
		t.Fatal("missing errors routes")
	}

	static := routesForHost(routes, "example.com")
	if !hasErrorFile(static, "{http.error.status_code} == 404", "/404.html", "/srv/sites/example.com/errors") {
		t.Fatalf("static site missing 404 file route: %#v", static)
	}
	if !hostListIncludes(static, "www.example.com") {
		t.Fatal("404/50x matchers missing alias")
	}
	if !hasErrorFile(static, "{http.error.status_code} in [502, 503, 504]", "/50x.html", "/srv/sites/example.com/errors") {
		t.Fatalf("static+api site missing 50x file route: %#v", static)
	}
	if !hasFallbackStatuses(static) {
		t.Fatalf("static+api site missing proxy fallbacks: %#v", static)
	}
	if fileRouteSetsStatus(static) {
		t.Fatal("file error route must not set a status code")
	}

	app := routesForHost(routes, "app.example.com")
	if hasExpr(app, "{http.error.status_code} == 404") {
		t.Fatal("app site should not get a 404 error page")
	}
	if !hasErrorFile(app, "{http.error.status_code} in [502, 503, 504]", "/50x.html", "/srv/sites/app.example.com/errors") {
		t.Fatalf("app site missing 50x file route: %#v", app)
	}
	if !fallbackFollowsFile(app) {
		t.Fatal("50x.html route must come before the built-in fallbacks")
	}
	if !hasFallbackStatuses(app) {
		t.Fatalf("app site missing proxy fallbacks: %#v", app)
	}

	whole := routesForHost(routes, "api.example.com")
	if hasExpr(whole, "{http.error.status_code} == 404") {
		t.Fatal("whole-host app route should not get a 404 error page")
	}
	if !hasFallbackStatuses(whole) {
		t.Fatal("whole-host app route missing proxy fallbacks")
	}

	if len(routesForHost(routes, "cp.example.com")) != 0 {
		t.Fatal("panel host must not appear under errors")
	}
	if len(routesForHost(routes, "box.example.com")) != 0 {
		t.Fatal("container site must not appear under errors")
	}
}

func errorRoutes(t *testing.T, raw []byte) []map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	apps := doc["apps"].(map[string]any)
	httpApp := apps["http"].(map[string]any)
	servers := httpApp["servers"].(map[string]any)
	srv0 := servers["srv0"].(map[string]any)
	block, ok := srv0["errors"].(map[string]any)
	if !ok {
		return nil
	}
	list, _ := block["routes"].([]any)
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		out = append(out, item.(map[string]any))
	}
	return out
}

func routesForHost(routes []map[string]any, host string) []map[string]any {
	var out []map[string]any
	for _, route := range routes {
		for _, h := range routeHosts(route) {
			if h == host {
				out = append(out, route)
				break
			}
		}
	}
	return out
}

func routeHosts(route map[string]any) []string {
	matches, _ := route["match"].([]any)
	if len(matches) == 0 {
		return nil
	}
	match, _ := matches[0].(map[string]any)
	raw, _ := match["host"].([]any)
	hosts := make([]string, 0, len(raw))
	for _, h := range raw {
		if s, ok := h.(string); ok {
			hosts = append(hosts, s)
		}
	}
	return hosts
}

func hostListIncludes(routes []map[string]any, host string) bool {
	for _, route := range routes {
		for _, h := range routeHosts(route) {
			if h == host {
				return true
			}
		}
	}
	return false
}

func routeExpr(route map[string]any) string {
	matches, _ := route["match"].([]any)
	if len(matches) == 0 {
		return ""
	}
	match, _ := matches[0].(map[string]any)
	expr, _ := match["expression"].(string)
	return expr
}

func hasExpr(routes []map[string]any, expr string) bool {
	for _, route := range routes {
		if routeExpr(route) == expr {
			return true
		}
	}
	return false
}

func hasErrorFile(routes []map[string]any, expr, uri, root string) bool {
	for _, route := range routes {
		if routeExpr(route) != expr {
			continue
		}
		matches, _ := route["match"].([]any)
		match, _ := matches[0].(map[string]any)
		file, _ := match["file"].(map[string]any)
		if file["root"] != root {
			continue
		}
		tries, _ := file["try_files"].([]any)
		if len(tries) != 1 || tries[0] != uri {
			continue
		}
		handles, _ := route["handle"].([]any)
		if len(handles) != 2 {
			continue
		}
		rewrite, _ := handles[0].(map[string]any)
		server, _ := handles[1].(map[string]any)
		if rewrite["handler"] == "rewrite" && rewrite["uri"] == uri && server["handler"] == "file_server" && server["root"] == root {
			return true
		}
	}
	return false
}

func fileRouteSetsStatus(routes []map[string]any) bool {
	for _, route := range routes {
		handles, _ := route["handle"].([]any)
		for _, item := range handles {
			handle, _ := item.(map[string]any)
			if handle["handler"] == "file_server" {
				if _, ok := handle["status_code"]; ok {
					return true
				}
			}
		}
	}
	return false
}

func hasFallbackStatuses(routes []map[string]any) bool {
	found := map[float64]bool{}
	for _, route := range routes {
		handles, _ := route["handle"].([]any)
		if len(handles) != 1 {
			continue
		}
		handle, _ := handles[0].(map[string]any)
		if handle["handler"] != "static_response" {
			continue
		}
		status, _ := handle["status_code"].(float64)
		body, _ := handle["body"].(string)
		if !strings.Contains(body, "Site unavailable") {
			continue
		}
		headers, _ := handle["headers"].(map[string]any)
		ctype, _ := headers["Content-Type"].([]any)
		if len(ctype) == 0 || ctype[0] != "text/html; charset=utf-8" {
			continue
		}
		found[status] = true
	}
	return found[502] && found[503] && found[504]
}

func fallbackFollowsFile(routes []map[string]any) bool {
	fileAt, fallbackAt := -1, -1
	for i, route := range routes {
		if strings.Contains(routeExpr(route), "in [502, 503, 504]") {
			fileAt = i
		}
		if routeExpr(route) == "{http.error.status_code} == 502" && fallbackAt < 0 {
			fallbackAt = i
		}
	}
	return fileAt >= 0 && fallbackAt > fileAt
}

func TestRenderMaintenanceAndDisabled(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: up.example.com
    type: static
    root: public
  - name: maint.example.com
    type: static
    root: public
    maintenance: true
    maintenance_message: "Back at six"
  - name: off.example.com
    type: app
    exec: ./bin/server
    disabled: true
`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := caddy.Render(cfg, caddy.RenderOptions{DisableHTTPS: true, HTTPListen: ":8080"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, "/srv/sites/up.example.com/public") {
		t.Fatalf("live site missing file root: %s", s)
	}
	if strings.Contains(s, "unix/"+sites.AppSocket("off.example.com")) {
		t.Fatal("disabled app should not reverse_proxy")
	}
	if !strings.Contains(s, "maint.example.com") || !strings.Contains(s, "Under maintenance") || !strings.Contains(s, "Back at six") {
		t.Fatalf("expected maintenance 503 body with message: %s", s)
	}
	if !strings.Contains(s, "Site disabled") || !strings.Contains(s, "This site is turned off.") {
		t.Fatalf("expected disabled page distinct from maintenance: %s", s)
	}
	if !strings.Contains(s, `"status_code": 503`) && !strings.Contains(s, `"status_code":503`) {
		t.Fatalf("expected 503: %s", s)
	}
	if !strings.Contains(s, "Retry-After") {
		t.Fatalf("expected Retry-After: %s", s)
	}
	if !strings.Contains(s, "off.example.com") {
		t.Fatal("disabled site host should still be present for 503")
	}
}
