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

	"github.com/weborpanel/webor/internal/auth"
	"github.com/weborpanel/webor/internal/config"
)

func envReq(t *testing.T, ts *httptest.Server, method, path, authz string, body any) (int, map[string]any, string) {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rdr = bytes.NewReader(raw)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, ts.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if authz != "" {
		if strings.HasPrefix(authz, "Bearer ") {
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
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	raw := buf.String()
	var out map[string]any
	_ = json.Unmarshal(buf.Bytes(), &out)
	return resp.StatusCode, out, raw
}

func setupEnvSite(t *testing.T) (*httptest.Server, *auth.Account, string, string) {
	t.Helper()
	ts, acct, sess, cfgPath := newApplyServer(t)
	if status, out := postApply(t, ts, sess, applyYAML, nil); status != 200 {
		ts.Close()
		t.Fatalf("apply: %d %+v", status, out)
	}
	return ts, acct, sess, cfgPath
}

func TestEnvListHidesValuesAndRevealReturnsOne(t *testing.T) {
	ts, _, sess, cfgPath := setupEnvSite(t)
	defer ts.Close()

	status, _, _ := envReq(t, ts, "PUT", "/api/sites/example.com/env/GO_API_URL", sess, map[string]any{"value": "https://api.example.com"})
	if status != 200 {
		t.Fatalf("put: %d", status)
	}
	status, _, _ = envReq(t, ts, "PUT", "/api/sites/example.com/env/PUBLIC_DASHBOARD_URL", sess, map[string]any{"value": "https://dash.example.com"})
	if status != 200 {
		t.Fatalf("put 2: %d", status)
	}

	status, out, raw := envReq(t, ts, "GET", "/api/sites/example.com/env", sess, nil)
	if status != 200 || out["ok"] != true {
		t.Fatalf("list: %d %+v", status, out)
	}
	if strings.Contains(raw, "https://api.example.com") || strings.Contains(raw, "https://dash.example.com") {
		t.Fatalf("list leaked a value: %s", raw)
	}
	keys, _ := out["keys"].([]any)
	if len(keys) != 2 {
		t.Fatalf("keys: %+v", out)
	}
	injected, _ := out["injected"].([]any)
	if len(injected) != 3 {
		t.Fatalf("injected: %+v", out)
	}

	status, out, raw = envReq(t, ts, "GET", "/api/sites/example.com/env/GO_API_URL", sess, nil)
	if status != 200 || out["value"] != "https://api.example.com" {
		t.Fatalf("reveal: %d %+v", status, out)
	}
	if strings.Contains(raw, "https://dash.example.com") {
		t.Fatalf("reveal leaked another key: %s", raw)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	site, _, ok := cfg.FindSite("example.com")
	if !ok || site.EnvFile == "" {
		t.Fatalf("env_file missing: %+v", site)
	}
}

func TestEnvPutReplacesAndDeleteRemoves(t *testing.T) {
	ts, _, sess, _ := setupEnvSite(t)
	defer ts.Close()

	status, _, _ := envReq(t, ts, "PUT", "/api/sites/example.com/env/SESSION_SECRET", sess, map[string]any{"value": "first"})
	if status != 200 {
		t.Fatalf("put: %d", status)
	}
	status, _, _ = envReq(t, ts, "PUT", "/api/sites/example.com/env/SESSION_SECRET", sess, map[string]any{"value": "second"})
	if status != 200 {
		t.Fatalf("replace: %d", status)
	}
	status, out, _ := envReq(t, ts, "GET", "/api/sites/example.com/env/SESSION_SECRET", sess, nil)
	if status != 200 || out["value"] != "second" {
		t.Fatalf("replaced: %d %+v", status, out)
	}

	status, _, _ = envReq(t, ts, "DELETE", "/api/sites/example.com/env/SESSION_SECRET", sess, nil)
	if status != 200 {
		t.Fatalf("delete: %d", status)
	}
	status, _, _ = envReq(t, ts, "GET", "/api/sites/example.com/env/SESSION_SECRET", sess, nil)
	if status != 404 {
		t.Fatalf("deleted still present: %d", status)
	}
	status, out, _ = envReq(t, ts, "GET", "/api/sites/example.com/env", sess, nil)
	keys, _ := out["keys"].([]any)
	if status != 200 || len(keys) != 0 {
		t.Fatalf("list after delete: %d %+v", status, out)
	}
}

func TestEnvDeployTokenRejected(t *testing.T) {
	ts, acct, sess, _ := setupEnvSite(t)
	defer ts.Close()
	if status, _, _ := envReq(t, ts, "PUT", "/api/sites/example.com/env/TOKEN_TEST", sess, map[string]any{"value": "hidden"}); status != 200 {
		t.Fatalf("setup put: %d", status)
	}
	plain, _, err := acct.CreateDeployToken("example.com", "ci", auth.AllDeployScopes, nil)
	if err != nil {
		t.Fatal(err)
	}
	authz := "Bearer " + plain
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/sites/example.com/env", nil},
		{"GET", "/api/sites/example.com/env/TOKEN_TEST", nil},
		{"PUT", "/api/sites/example.com/env/TOKEN_TEST", map[string]any{"value": "nope"}},
		{"DELETE", "/api/sites/example.com/env/TOKEN_TEST", nil},
	} {
		status, _, raw := envReq(t, ts, tc.method, tc.path, authz, tc.body)
		if status != 401 {
			t.Fatalf("%s %s token: %d %s", tc.method, tc.path, status, raw)
		}
		if strings.Contains(raw, "hidden") || strings.Contains(raw, "nope") {
			t.Fatalf("token response leaked a value: %s", raw)
		}
	}
}

func TestSecretsPostReplacesExistingKey(t *testing.T) {
	ts, _, sess, cfgPath := setupEnvSite(t)
	defer ts.Close()
	secretFile := filepath.Join(filepath.Dir(cfgPath), "secrets", "example.com.env")

	status, _, _ := envReq(t, ts, "POST", "/api/sites/example.com/secrets", sess, map[string]any{"key": "GO_API_URL", "value": "one"})
	if status != 200 {
		t.Fatalf("first secret: %d", status)
	}
	status, _, _ = envReq(t, ts, "POST", "/api/sites/example.com/secrets", sess, map[string]any{"key": "GO_API_URL", "value": "two"})
	if status != 200 {
		t.Fatalf("replace secret: %d", status)
	}
	data, err := os.ReadFile(secretFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "GO_API_URL=two") || strings.Contains(string(data), "GO_API_URL=one") {
		t.Fatalf("secret file: %s", data)
	}
}
