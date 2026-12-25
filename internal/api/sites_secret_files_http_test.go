package api_test

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weborpanel/webor/internal/secretfiles"
	"github.com/weborpanel/webor/internal/sites"
)

func secretFileReq(t *testing.T, ts *httptest.Server, method, path, sess string, body []byte) (int, map[string]any, string) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, ts.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	if sess != "" {
		req.AddCookie(&http.Cookie{Name: "webor_session", Value: sess})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out, string(raw)
}

func serviceAccountJSON(t *testing.T) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	raw, err := json.Marshal(map[string]string{
		"type":         "service_account",
		"project_id":   "demo",
		"client_email": "svc@demo.iam.gserviceaccount.com",
		"private_key":  string(pemBytes),
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSecretFileUploadListHidesContents(t *testing.T) {
	prev := sites.RootDir
	sites.RootDir = t.TempDir()
	t.Cleanup(func() { sites.RootDir = prev })

	ts, _, sess, cfgPath := setupEnvSite(t)
	defer ts.Close()

	payload := serviceAccountJSON(t)
	status, out, raw := secretFileReq(t, ts, "PUT", "/api/sites/example.com/secret-files/firebase-adminsdk.json?env=FIREBASE_CREDENTIALS", sess, payload)
	if status != 200 || out["ok"] != true {
		t.Fatalf("put: %d %s", status, raw)
	}
	path, _ := out["path"].(string)
	if path != secretfiles.RuntimePath("example.com", "firebase-adminsdk.json") {
		t.Fatalf("path: %v", out)
	}
	if strings.Contains(raw, "PRIVATE KEY") {
		t.Fatalf("put response leaked key: %s", raw)
	}

	status, _, raw = secretFileReq(t, ts, "GET", "/api/sites/example.com/secret-files", sess, nil)
	if status != 200 {
		t.Fatalf("list: %d %s", status, raw)
	}
	if strings.Contains(raw, "PRIVATE KEY") || strings.Contains(raw, "svc@demo") {
		t.Fatalf("list leaked contents: %s", raw)
	}

	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("runtime file: %v", err)
	}
	stateDir := filepath.Dir(cfgPath)
	canon := secretfiles.CanonicalPath(stateDir, "example.com", "firebase-adminsdk.json")
	if _, err := os.Stat(canon); err != nil {
		t.Fatal(err)
	}

	envFile := filepath.Join(stateDir, "secrets", "example.com.env")
	envData, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(envData), "FIREBASE_CREDENTIALS="+path) {
		t.Fatalf("env not set: %s", envData)
	}

	status, _, raw = secretFileReq(t, ts, "PUT", "/api/sites/example.com/secret-files/..%2Fescape.json", sess, payload)
	if status == 200 {
		t.Fatalf("traversal accepted: %s", raw)
	}

	status, _, raw = secretFileReq(t, ts, "DELETE", "/api/sites/example.com/secret-files/firebase-adminsdk.json", sess, nil)
	if status != 200 {
		t.Fatalf("delete: %d %s", status, raw)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("runtime remained: %v", err)
	}
}

func TestSecretFileRejectsBadServiceAccount(t *testing.T) {
	prev := sites.RootDir
	sites.RootDir = t.TempDir()
	t.Cleanup(func() { sites.RootDir = prev })
	ts, _, sess, _ := setupEnvSite(t)
	defer ts.Close()
	status, _, raw := secretFileReq(t, ts, "PUT", "/api/sites/example.com/secret-files/firebase-adminsdk.json", sess, []byte(`{"type":"service_account"}`))
	if status != 400 {
		t.Fatalf("expected 400, got %d %s", status, raw)
	}
}
