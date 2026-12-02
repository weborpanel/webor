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
	"github.com/weborpanel/webor/internal/manifest"
)

func TestListApprovalsShowsCopyCommand(t *testing.T) {
	dir := t.TempDir()
	db, err := config.OpenDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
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
	created, err := (&auth.Store{DB: db}).Create(manifest.ApplyOp, map[string]any{
		"site":      "example.com",
		"plan_hash": "abcdef1234567890",
		"lines":     []string{"create Valkey"},
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := &api.Server{Account: acct, ConfigPath: filepath.Join(dir, "config.yaml")}
	mux := http.NewServeMux()
	srv.MountApprovals(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/approvals", nil)
	req.AddCookie(&http.Cookie{Name: "webor_session", Value: sess})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		OK        bool `json:"ok"`
		Approvals []struct {
			ID       string   `json:"id"`
			Site     string   `json:"site"`
			Command  string   `json:"command"`
			Lines    []string `json:"lines"`
			PlanHash string   `json:"plan_hash"`
		} `json:"approvals"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || !out.OK || len(out.Approvals) != 1 {
		t.Fatalf("list: %d %+v", resp.StatusCode, out)
	}
	got := out.Approvals[0]
	if got.ID != created.ID || got.Site != "example.com" || got.Command != "sudo wbr approve "+created.ID {
		t.Fatalf("item: %+v", got)
	}
	if len(got.Lines) != 1 || got.Lines[0] != "create Valkey" || got.PlanHash != "abcdef123456" {
		t.Fatalf("plan: %+v", got)
	}
}
