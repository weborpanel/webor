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

	stepUp(t, ts, sess)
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
	stepUp(t, ts, sess)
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

func stepUp(t *testing.T, ts *httptest.Server, sess string) {
	t.Helper()
	if status, out, _ := envReq(t, ts, "POST", "/api/auth/step-up", sess, map[string]any{"secret": "correct-horse"}); status != 200 {
		t.Fatalf("step-up: %d %+v", status, out)
	}
}

func TestEnvRevealNeedsStepUp(t *testing.T) {
	ts, _, sess, _ := setupEnvSite(t)
	defer ts.Close()
	if status, _, _ := envReq(t, ts, "PUT", "/api/sites/example.com/env/API_KEY", sess, map[string]any{"value": "sk-live-123"}); status != 200 {
		t.Fatalf("put: %d", status)
	}

	status, out, raw := envReq(t, ts, "GET", "/api/sites/example.com/env/API_KEY", sess, nil)
	if status != 403 || out["code"] != "step_up_required" || out["method"] != "password" {
		t.Fatalf("reveal before step-up: %d %+v", status, out)
	}
	if strings.Contains(raw, "sk-live-123") {
		t.Fatalf("leaked before step-up: %s", raw)
	}

	status, out, _ = envReq(t, ts, "GET", "/api/auth/step-up", sess, nil)
	if status != 200 || out["active"] != false || out["method"] != "password" {
		t.Fatalf("status before: %d %+v", status, out)
	}
	if status, _, _ := envReq(t, ts, "POST", "/api/auth/step-up", sess, map[string]any{"secret": "wrong"}); status != 403 {
		t.Fatalf("wrong password accepted: %d", status)
	}
	if status, _, _ := envReq(t, ts, "GET", "/api/sites/example.com/env/API_KEY", sess, nil); status != 403 {
		t.Fatalf("reveal after wrong password: %d", status)
	}

	stepUp(t, ts, sess)
	status, out, _ = envReq(t, ts, "GET", "/api/auth/step-up", sess, nil)
	if status != 200 || out["active"] != true {
		t.Fatalf("status after: %d %+v", status, out)
	}
	status, out, _ = envReq(t, ts, "GET", "/api/sites/example.com/env/API_KEY", sess, nil)
	if status != 200 || out["value"] != "sk-live-123" {
		t.Fatalf("reveal after step-up: %d %+v", status, out)
	}
}

func TestStepUpIsPerSession(t *testing.T) {
	ts, acct, sess, _ := setupEnvSite(t)
	defer ts.Close()
	if status, _, _ := envReq(t, ts, "PUT", "/api/sites/example.com/env/API_KEY", sess, map[string]any{"value": "v"}); status != 200 {
		t.Fatalf("put: %d", status)
	}
	stepUp(t, ts, sess)
	other, _, err := acct.CreateSession("127.0.0.1", "other")
	if err != nil {
		t.Fatal(err)
	}
	if status, _, _ := envReq(t, ts, "GET", "/api/sites/example.com/env/API_KEY", other, nil); status != 403 {
		t.Fatalf("other session reused step-up: %d", status)
	}
}

func TestSecretEventsAudited(t *testing.T) {
	ts, acct, sess, _ := setupEnvSite(t)
	defer ts.Close()
	const value = "super-secret-value-42"
	if status, _, _ := envReq(t, ts, "PUT", "/api/sites/example.com/env/DB_PASS", sess, map[string]any{"value": value}); status != 200 {
		t.Fatalf("put: %d", status)
	}
	stepUp(t, ts, sess)
	if status, _, _ := envReq(t, ts, "GET", "/api/sites/example.com/env/DB_PASS", sess, nil); status != 200 {
		t.Fatalf("reveal: %d", status)
	}
	if status, _, _ := envReq(t, ts, "DELETE", "/api/sites/example.com/env/DB_PASS", sess, nil); status != 200 {
		t.Fatalf("delete: %d", status)
	}

	rows, err := acct.DB.Query(`SELECT actor, operation, args_json, result FROM audit_events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ops []string
	for rows.Next() {
		var actor, op, args, result string
		if err := rows.Scan(&actor, &op, &args, &result); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(args, value) || strings.Contains(result, value) {
			t.Fatalf("audit leaked the value: %s %s %s", op, args, result)
		}
		if strings.HasPrefix(op, "Secret") && (!strings.Contains(args, `"key":"DB_PASS"`) || !strings.Contains(args, `"site":"example.com"`) || actor != "panel") {
			t.Fatalf("audit row: %s %s %s", actor, op, args)
		}
		ops = append(ops, op)
	}
	got := strings.Join(ops, ",")
	if !strings.Contains(got, "SecretSet,StepUp,SecretReveal,SecretDelete") {
		t.Fatalf("audit ops: %s", got)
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
		{"PUT", "/api/sites/example.com/env", map[string]any{"content": "TOKEN_TEST=nope"}},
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

func TestEnvBulkPasteMergesAndHidesValues(t *testing.T) {
	ts, _, sess, cfgPath := setupEnvSite(t)
	defer ts.Close()
	secretFile := filepath.Join(filepath.Dir(cfgPath), "secrets", "example.com.env")

	if status, _, _ := envReq(t, ts, "PUT", "/api/sites/example.com/env/KEEP_ME", sess, map[string]any{"value": "keep-secret"}); status != 200 {
		t.Fatalf("seed keep: %d", status)
	}
	if status, _, _ := envReq(t, ts, "PUT", "/api/sites/example.com/env/UPDATE_ME", sess, map[string]any{"value": "old-secret"}); status != 200 {
		t.Fatalf("seed update: %d", status)
	}

	paste := "# batch\nexport UPDATE_ME=\"new-secret\"\nNEW_KEY='added-secret'\n"
	status, out, raw := envReq(t, ts, "PUT", "/api/sites/example.com/env", sess, map[string]any{"content": paste})
	if status != 200 || out["ok"] != true {
		t.Fatalf("paste: %d %+v", status, out)
	}
	if strings.Contains(raw, "new-secret") || strings.Contains(raw, "added-secret") || strings.Contains(raw, "keep-secret") {
		t.Fatalf("paste response leaked a value: %s", raw)
	}
	keys, _ := out["keys"].([]any)
	if len(keys) != 2 {
		t.Fatalf("keys: %+v", out)
	}

	status, out, raw = envReq(t, ts, "GET", "/api/sites/example.com/env", sess, nil)
	if status != 200 {
		t.Fatalf("list: %d", status)
	}
	if strings.Contains(raw, "keep-secret") || strings.Contains(raw, "new-secret") || strings.Contains(raw, "added-secret") {
		t.Fatalf("list leaked a value: %s", raw)
	}
	listed, _ := out["keys"].([]any)
	if len(listed) != 3 {
		t.Fatalf("list keys: %+v", out)
	}

	data, err := os.ReadFile(secretFile)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, line := range []string{"KEEP_ME=keep-secret\n", "UPDATE_ME=new-secret\n", "NEW_KEY=added-secret\n"} {
		if !strings.Contains(got, line) {
			t.Fatalf("secret file missing %q: %s", line, got)
		}
	}
	if strings.Contains(got, `UPDATE_ME="new-secret"`) || strings.Contains(got, "UPDATE_ME=old-secret") {
		t.Fatalf("secret file quoting or stale value: %s", got)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	site, _, ok := cfg.FindSite("example.com")
	if !ok || site.EnvFile == "" {
		t.Fatalf("env_file missing: %+v", site)
	}

	stepUp(t, ts, sess)
	status, out, _ = envReq(t, ts, "GET", "/api/sites/example.com/env/KEEP_ME", sess, nil)
	if status != 200 || out["value"] != "keep-secret" {
		t.Fatalf("keep: %d %+v", status, out)
	}
	status, out, _ = envReq(t, ts, "GET", "/api/sites/example.com/env/UPDATE_ME", sess, nil)
	if status != 200 || out["value"] != "new-secret" {
		t.Fatalf("update: %d %+v", status, out)
	}
}

func TestEnvBulkPasteRejectsWholePaste(t *testing.T) {
	ts, _, sess, cfgPath := setupEnvSite(t)
	defer ts.Close()
	secretFile := filepath.Join(filepath.Dir(cfgPath), "secrets", "example.com.env")

	if status, _, _ := envReq(t, ts, "PUT", "/api/sites/example.com/env/KEEP_ME", sess, map[string]any{"value": "keep-secret"}); status != 200 {
		t.Fatalf("seed: %d", status)
	}
	before, err := os.ReadFile(secretFile)
	if err != nil {
		t.Fatal(err)
	}

	status, out, raw := envReq(t, ts, "PUT", "/api/sites/example.com/env", sess, map[string]any{
		"content": "GOOD=ok\nPORT=8080\n",
	})
	if status != 400 {
		t.Fatalf("injected: %d %+v", status, out)
	}
	if strings.Contains(raw, "8080") || strings.Contains(fmtErr(out), "8080") {
		t.Fatalf("error leaked a value: %s", raw)
	}
	after, err := os.ReadFile(secretFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("file changed after rejected paste: %s", after)
	}

	status, _, raw = envReq(t, ts, "PUT", "/api/sites/example.com/env", sess, map[string]any{
		"content": "GOOD=ok\nBAD KEY=nope\n",
	})
	if status != 400 {
		t.Fatalf("invalid key: %d %s", status, raw)
	}
	after, err = os.ReadFile(secretFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("file changed after invalid paste: %s", after)
	}
}

func fmtErr(out map[string]any) string {
	if out == nil {
		return ""
	}
	s, _ := out["error"].(string)
	return s
}

func TestEnvBulkPasteAuditedWithoutValues(t *testing.T) {
	ts, acct, sess, _ := setupEnvSite(t)
	defer ts.Close()
	const secret = "paste-secret-value-99"
	status, _, raw := envReq(t, ts, "PUT", "/api/sites/example.com/env", sess, map[string]any{
		"content": "ALPHA=" + secret + "\nBETA=other-secret\n",
	})
	if status != 200 {
		t.Fatalf("paste: %d %s", status, raw)
	}

	rows, err := acct.DB.Query(`SELECT operation, args_json, result FROM audit_events WHERE operation = 'SecretSet' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var op, args, result string
		if err := rows.Scan(&op, &args, &result); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(args, secret) || strings.Contains(result, secret) || strings.Contains(args, "other-secret") {
			t.Fatalf("audit leaked a value: %s %s", args, result)
		}
		if strings.Contains(args, `"key":"ALPHA"`) {
			keys = append(keys, "ALPHA")
		}
		if strings.Contains(args, `"key":"BETA"`) {
			keys = append(keys, "BETA")
		}
	}
	if len(keys) != 2 {
		t.Fatalf("audit keys: %v", keys)
	}
}
