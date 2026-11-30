package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/weborpanel/webor/internal/api"
	"github.com/weborpanel/webor/internal/auth"
	"github.com/weborpanel/webor/internal/config"
)

func setupRoutesAPI(t *testing.T, site config.Site) (*http.ServeMux, string, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := config.OpenDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	acct := &auth.Account{DB: db}
	tok, _, err := acct.EnsureSetupToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := acct.CompleteSetup(tok, "admin@example.com", "correct-horse"); err != nil {
		t.Fatal(err)
	}
	sess, _, err := acct.CreateSession("127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	cfg := &config.Config{Version: 1, Sites: []config.Site{site}}
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	srv := &api.Server{Account: acct, ConfigPath: cfgPath}
	mux := http.NewServeMux()
	srv.MountSites(mux)
	return mux, sess, site.Name
}

func TestListRoutesOmitsStaticCatchAll(t *testing.T) {
	mux, sess, name := setupRoutesAPI(t, config.Site{
		Name: "static.example.com",
		Type: config.SiteTypeStatic,
		Routes: []config.SiteRoute{
			{Name: "api", Handler: config.RouteHandlerApp, Enabled: true, Path: "/api", Exec: "./server", Port: 21001},
		},
	})

	req := httptest.NewRequest("GET", "/api/sites/"+name+"/routes", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: sess})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		OK     bool `json:"ok"`
		Routes []struct {
			Name    string `json:"name"`
			Handler string `json:"handler"`
		} `json:"routes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.OK || len(body.Routes) != 1 || body.Routes[0].Name != "api" {
		t.Fatalf("want only app route api, got %s", rec.Body.String())
	}
	if body.Routes[0].Handler != config.RouteHandlerApp {
		t.Fatalf("handler=%q", body.Routes[0].Handler)
	}
}

func TestDeleteStaticCatchAllRejected(t *testing.T) {
	mux, sess, name := setupRoutesAPI(t, config.Site{
		Name: "only.example.com",
		Type: config.SiteTypeStatic,
	})

	req := httptest.NewRequest("DELETE", "/api/sites/"+name+"/routes/web", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: sess})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("delete static: %d %s", rec.Code, rec.Body.String())
	}

	// Still not listed as a serving path.
	req = httptest.NewRequest("GET", "/api/sites/"+name+"/routes", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: sess})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Routes     []any          `json:"routes"`
		StaticRoot map[string]any `json:"static_root"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Routes) != 0 {
		t.Fatalf("static catch-all should not appear in serving paths: %s", rec.Body.String())
	}
	if body.StaticRoot["dir"] != "public" || body.StaticRoot["serving"] != true {
		t.Fatalf("static_root hint: %s", rec.Body.String())
	}
}
