package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weborpanel/webor/internal/api"
	"github.com/weborpanel/webor/internal/auth"
	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/manifest"
)

const applyYAML = `
version: 1
site: example.com
routes:
  - name: web
    path: /
    static: dist
    spa: true
`

func newApplyServer(t *testing.T) (*httptest.Server, *auth.Account, string, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := config.OpenDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	acct := &auth.Account{DB: db}
	setup, _, err := acct.EnsureSetupToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := acct.CompleteSetup(setup, "admin@example.com", "correct-horse"); err != nil {
		t.Fatal(err)
	}
	sess, _, err := acct.CreateSession("127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	srv := &api.Server{Account: acct, ConfigPath: cfgPath, StateDir: dir}
	mux := http.NewServeMux()
	srv.MountAuth(mux)
	srv.MountSites(mux)
	srv.MountCLI(mux)
	return httptest.NewServer(mux), acct, sess, cfgPath
}

func postApply(t *testing.T, ts *httptest.Server, authz, manifest string, extra map[string]any) (int, map[string]any) {
	t.Helper()
	body := map[string]any{"manifest": manifest}
	for k, v := range extra {
		body[k] = v
	}
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", ts.URL+"/api/sites/example.com/apply", bytes.NewReader(raw))
	if authz != "" {
		if len(authz) > 6 && authz[:6] == "Bearer" {
			req.Header.Set("Authorization", authz)
		} else {
			req.AddCookie(&http.Cookie{Name: "webor_session", Value: authz})
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestApplyDryRunWritesNothing(t *testing.T) {
	ts, _, sess, cfgPath := newApplyServer(t)
	defer ts.Close()
	before, _ := os.ReadFile(cfgPath)
	status, out := postApply(t, ts, sess, applyYAML, map[string]any{"dry_run": true})
	if status != 200 || out["dry_run"] != true || out["hash"] == "" {
		t.Fatalf("dry run: %d %+v", status, out)
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Fatalf("dry run wrote config: %s", after)
	}
	status2, out2 := postApply(t, ts, sess, applyYAML, map[string]any{"dry_run": true})
	if out["hash"] != out2["hash"] || status2 != 200 {
		t.Fatalf("hash drift %v %v", out["hash"], out2["hash"])
	}
}

func TestApplySwappedPlan(t *testing.T) {
	ts, _, sess, _ := newApplyServer(t)
	defer ts.Close()
	_, out := postApply(t, ts, sess, applyYAML, map[string]any{"dry_run": true})
	status, swapped := postApply(t, ts, sess, applyYAML, map[string]any{"hash": "deadbeef"})
	if status != 409 || swapped["code"] != float64(12) {
		t.Fatalf("swap: %d %+v (first hash %v)", status, swapped, out["hash"])
	}
}

func TestSecondApplyNoChange(t *testing.T) {
	ts, _, sess, _ := newApplyServer(t)
	defer ts.Close()
	status, out := postApply(t, ts, sess, applyYAML, nil)
	if status != 200 || out["code"] != float64(0) {
		t.Fatalf("first: %d %+v", status, out)
	}
	status, out = postApply(t, ts, sess, applyYAML, nil)
	if status != 200 {
		t.Fatalf("second: %d %+v", status, out)
	}
	actions, _ := out["actions"].([]any)
	if len(actions) != 0 {
		t.Fatalf("second actions: %+v", out)
	}
}

func TestDeployTokenCannotCreateSite(t *testing.T) {
	ts, acct, _, _ := newApplyServer(t)
	defer ts.Close()
	plain, _, err := acct.CreateDeployToken("example.com", "ci", auth.AllDeployScopes, nil)
	if err != nil {
		t.Fatal(err)
	}
	status, out := postApply(t, ts, "Bearer "+plain, applyYAML, nil)
	if status != 403 || out["error"] != "deploy token cannot create a site" {
		t.Fatalf("token create: %d %+v", status, out)
	}
}

func TestDeployTokenPendingPrivileged(t *testing.T) {
	ts, acct, sess, _ := newApplyServer(t)
	defer ts.Close()
	if status, out := postApply(t, ts, sess, applyYAML, nil); status != 200 {
		t.Fatalf("setup: %d %+v", status, out)
	}
	plain, _, err := acct.CreateDeployToken("example.com", "ci", auth.AllDeployScopes, nil)
	if err != nil {
		t.Fatal(err)
	}
	yaml := applyYAML + "cache:\n  engine: valkey\n"
	status, out := postApply(t, ts, "Bearer "+plain, yaml, nil)
	if status != 409 || out["code"] != float64(13) {
		t.Fatalf("ci pending: %d %+v", status, out)
	}
}

func TestApprovalDenyExpireReplay(t *testing.T) {
	ts, acct, sess, _ := newApplyServer(t)
	defer ts.Close()
	yaml := applyYAML + "cache:\n  engine: valkey\n"
	status, out := postApply(t, ts, sess, yaml, nil)
	if status != 409 || out["code"] != float64(13) {
		t.Fatalf("open: %d %+v", status, out)
	}
	id, _ := out["approval_id"].(string)
	store := &auth.Store{DB: acct.DB}
	if err := store.Deny(id, "root"); err != nil {
		t.Fatal(err)
	}
	status, denied := postApply(t, ts, sess, yaml, map[string]any{"approval_id": id})
	if denied["code"] != float64(11) {
		t.Fatalf("deny: %d %+v", status, denied)
	}

	status, out = postApply(t, ts, sess, yaml, nil)
	id, _ = out["approval_id"].(string)
	if status != 409 {
		t.Fatalf("reopen: %d %+v", status, out)
	}
	if _, err := acct.DB.Exec(`UPDATE approvals SET expires_at = '2000-01-01T00:00:00Z' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	_, expired := postApply(t, ts, sess, yaml, map[string]any{"approval_id": id})
	if expired["code"] != float64(10) {
		t.Fatalf("expire: %+v", expired)
	}

	status, out = postApply(t, ts, sess, yaml, nil)
	id, _ = out["approval_id"].(string)
	if err := store.Approve(id, "root"); err != nil {
		t.Fatal(err)
	}
	status, done := postApply(t, ts, sess, yaml, map[string]any{"approval_id": id})
	if status != 200 || done["code"] != float64(0) {
		t.Fatalf("consume: %d %+v", status, done)
	}
	_, replay := postApply(t, ts, sess, yaml, map[string]any{"approval_id": id})
	if replay["code"] != float64(12) {
		t.Fatalf("replay: %+v", replay)
	}
	_ = manifest.ApplyOp
}

func TestApplyNodeWebReplacesStaticCatchAll(t *testing.T) {
	ts, _, sess, cfgPath := newApplyServer(t)
	defer ts.Close()
	if status, out := postApply(t, ts, sess, applyYAML, nil); status != 200 {
		t.Fatalf("static apply: %d %+v", status, out)
	}
	yaml := `
version: 1
site: example.com
routes:
  - name: web
    path: /
    runtime: node
    node: "22"
    entry: build/index.js
`
	status, dry := postApply(t, ts, sess, yaml, map[string]any{"dry_run": true})
	if status != 200 {
		t.Fatalf("dry run: %d %+v", status, dry)
	}
	actions, _ := dry["actions"].([]any)
	if len(actions) != 1 {
		t.Fatalf("want replace: %+v", dry)
	}
	status, out := postApply(t, ts, sess, yaml, nil)
	if status != 200 || out["code"] != float64(0) {
		t.Fatalf("replace apply: %d %+v", status, out)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	site, _, ok := cfg.FindSite("example.com")
	if !ok {
		t.Fatal("site missing")
	}
	route, _, ok := site.FindRoute("web")
	if !ok || route.Handler != config.RouteHandlerApp || route.Exec != "build/index.js" || route.Port == 0 {
		t.Fatalf("web route: %+v", route)
	}
	if len(site.AppRoutes()) != 1 {
		t.Fatalf("app routes: %+v", site.Routes)
	}
}

func TestApplyBinaryRoute(t *testing.T) {
	ts, _, sess, cfgPath := newApplyServer(t)
	defer ts.Close()
	yaml := `
version: 1
site: example.com
routes:
  - name: web
    path: /
    runtime: binary
    entry: ./cmd/api
jobs:
  - name: worker
    runtime: binary
    entry: ./cmd/worker
`
	status, out := postApply(t, ts, sess, yaml, nil)
	if status != 200 || out["code"] != float64(0) {
		t.Fatalf("apply: %d %+v", status, out)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	site, _, ok := cfg.FindSite("example.com")
	if !ok {
		t.Fatal("site missing")
	}
	route, _, ok := site.FindRoute("web")
	if !ok || route.Runtime != nil || route.Exec != "server" {
		t.Fatalf("binary route: %+v", route)
	}
	job, _, ok := site.FindJob("worker")
	if !ok || job.Exec != "./processes/worker/server" {
		t.Fatalf("job: %+v", job)
	}
}

func applyActionKinds(out map[string]any) []string {
	var kinds []string
	actions, _ := out["actions"].([]any)
	for _, a := range actions {
		if m, ok := a.(map[string]any); ok {
			kind, _ := m["kind"].(string)
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

func TestApplyNodeRouteEditKeepsPanelFields(t *testing.T) {
	ts, _, sess, cfgPath := newApplyServer(t)
	defer ts.Close()
	base := `
version: 1
site: example.com
routes:
  - name: api
    path: /api
    runtime: node
    node: "22"
    entry: server.js
`
	if status, out := postApply(t, ts, sess, base, nil); status != 200 || out["code"] != float64(0) {
		t.Fatalf("first apply: %d %+v", status, out)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	site, idx, _ := cfg.FindSite("example.com")
	route, ri, ok := site.FindRoute("api")
	if !ok || route.Port == 0 {
		t.Fatalf("api route: %+v", route)
	}
	port := route.Port
	cfg.Sites[idx].Routes[ri].Persist = []string{"data"}
	cfg.Sites[idx].Routes[ri].StripPrefix = true
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	edited := strings.NewReplacer(`"22"`, `"24"`, "path: /api", "path: /v1", "server.js", "dist/main.js").Replace(base)
	status, dry := postApply(t, ts, sess, edited, map[string]any{"dry_run": true})
	if kinds := applyActionKinds(dry); status != 200 || len(kinds) != 1 || kinds[0] != "update_route" {
		t.Fatalf("dry run: %d %+v", status, dry)
	}
	if status, out := postApply(t, ts, sess, edited, nil); status != 200 || out["code"] != float64(0) {
		t.Fatalf("edit apply: %d %+v", status, out)
	}
	cfg, err = config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	site, _, _ = cfg.FindSite("example.com")
	route, _, _ = site.FindRoute("api")
	if route.Path != "/v1" || route.Exec != "dist/main.js" || route.Runtime == nil || route.Runtime.Version != "24" {
		t.Fatalf("route not updated: %+v", route)
	}
	if route.Port != port || !route.StripPrefix || len(route.Persist) != 1 || route.Persist[0] != "data" {
		t.Fatalf("panel fields lost: %+v", route)
	}
	status, again := postApply(t, ts, sess, edited, map[string]any{"dry_run": true})
	if kinds := applyActionKinds(again); status != 200 || len(kinds) != 0 {
		t.Fatalf("second plan: %d %+v", status, again)
	}
}

func TestApplyStaticRouteEditKeepsDir(t *testing.T) {
	ts, _, sess, cfgPath := newApplyServer(t)
	defer ts.Close()
	base := `
version: 1
site: example.com
routes:
  - name: docs
    path: /docs
    static: dist
`
	if status, out := postApply(t, ts, sess, base, nil); status != 200 || out["code"] != float64(0) {
		t.Fatalf("first apply: %d %+v", status, out)
	}
	edited := strings.Replace(base, "path: /docs", "path: /help\n    spa: true", 1)
	if status, out := postApply(t, ts, sess, edited, nil); status != 200 || out["code"] != float64(0) {
		t.Fatalf("edit apply: %d %+v", status, out)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	site, _, _ := cfg.FindSite("example.com")
	route, _, _ := site.FindRoute("docs")
	if route.Path != "/help" || !route.SpaFallback || route.Dir != "docs" {
		t.Fatalf("static route: %+v", route)
	}
}

func TestApplyPostgresIsPrivileged(t *testing.T) {
	ts, _, sess, _ := newApplyServer(t)
	defer ts.Close()
	yaml := applyYAML + "databases:\n  - name: main\n    engine: postgres\n"
	status, out := postApply(t, ts, sess, yaml, map[string]any{"dry_run": true})
	if status != 200 || out["privileged"] != true {
		t.Fatalf("dry run: %d %+v", status, out)
	}
}

func TestApplyCopiesSecretIntoEnvKey(t *testing.T) {
	ts, _, sess, cfgPath := newApplyServer(t)
	defer ts.Close()
	if status, out := postApply(t, ts, sess, applyYAML, nil); status != 200 {
		t.Fatalf("setup: %d %+v", status, out)
	}
	status, _, raw := envReq(t, ts, "POST", "/api/sites/example.com/secrets", sess, map[string]any{
		"key": "DATABASE_URL", "value": "postgres://example",
	})
	if status != 200 {
		t.Fatalf("secret: %d %s", status, raw)
	}
	yaml := applyYAML + "env:\n  APP_DATABASE_URL: ${secret.DATABASE_URL}\n"
	status, out := postApply(t, ts, sess, yaml, nil)
	if status != 200 || out["code"] != float64(0) {
		t.Fatalf("apply: %d %+v", status, out)
	}
	secretFile := filepath.Join(filepath.Dir(cfgPath), "secrets", "example.com.env")
	data, err := os.ReadFile(secretFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "DATABASE_URL=postgres://example") {
		t.Fatalf("secret missing from env file")
	}
	if !strings.Contains(text, "APP_DATABASE_URL=postgres://example") {
		t.Fatalf("secret was not copied onto APP_DATABASE_URL")
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	site, _, ok := cfg.FindSite("example.com")
	if !ok || site.EnvFile == "" {
		t.Fatalf("env_file not set: %+v", site)
	}
}
