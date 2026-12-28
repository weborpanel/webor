package api_test

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/weborpanel/webor/internal/auth"
	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/helper"
	"github.com/weborpanel/webor/internal/ipc"
)

// fakeHelperOps answers each helper op with a canned result and records requests.
func fakeHelperOps(t *testing.T, results map[string]any) (string, <-chan ipc.Request) {
	t.Helper()
	dir, err := os.MkdirTemp("", "wh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "h.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	reqs := make(chan ipc.Request, 32)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			var req ipc.Request
			_ = json.NewDecoder(conn).Decode(&req)
			select {
			case reqs <- req:
			default:
			}
			resp := ipc.Response{ID: req.ID, OK: true}
			if res, ok := results[req.Operation]; ok {
				msg, _ := json.Marshal(res)
				resp.Message = string(msg)
			} else {
				resp = ipc.Response{ID: req.ID, OK: false, Error: "unexpected op " + req.Operation}
			}
			_ = json.NewEncoder(conn).Encode(resp)
			_ = conn.Close()
		}
	}()
	return sock, reqs
}

func engineStatuses() map[string]any {
	return map[string]any{
		ipc.OpPostgresStatus: helper.PostgresStatusResult{Installed: true, Active: true, Version: "17.6", Unit: "postgresql"},
		ipc.OpMariaDBStatus:  helper.MariaDBStatusResult{Message: "mariadb/mysql client not found"},
		ipc.OpValkeyStatus:   helper.ValkeyStatusResult{Installed: true, Version: "8.1.1"},
		ipc.OpInstallMariaDB: "mariadb installed and enabled",
	}
}

func engineReq(t *testing.T, mux *http.ServeMux, method, path, sess, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if sess != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: sess})
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func enginesByName(t *testing.T, out map[string]any) map[string]map[string]any {
	t.Helper()
	list, _ := out["engines"].([]any)
	byName := map[string]map[string]any{}
	for _, e := range list {
		m, _ := e.(map[string]any)
		name, _ := m["engine"].(string)
		byName[name] = m
	}
	return byName
}

func TestEnginesListShowsStatusVersionAndSites(t *testing.T) {
	srv, mux, sess := setupDeployAPI(t)
	sock, _ := fakeHelperOps(t, engineStatuses())
	srv.HelperSocket = sock
	cfg, err := config.Load(srv.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Sites[0].Databases = []config.SiteDatabase{{ID: "main", Engine: "postgres"}, {ID: "audit", Engine: "postgres"}}
	cfg.Sites[0].Cache = "valkey"
	cfg.Sites[1].Databases = []config.SiteDatabase{{ID: "data", Engine: "sqlite"}}
	if err := config.Save(srv.ConfigPath, cfg); err != nil {
		t.Fatal(err)
	}

	status, out := engineReq(t, mux, "GET", "/api/engines", sess, "")
	if status != 200 {
		t.Fatalf("list: %d %+v", status, out)
	}
	e := enginesByName(t, out)
	pg := e["postgres"]
	if pg["installed"] != true || pg["active"] != true || pg["version"] != "17.6" || pg["unit"] != "postgresql" {
		t.Fatalf("postgres: %+v", pg)
	}
	sites, _ := pg["sites"].([]any)
	if len(sites) != 1 || sites[0].(map[string]any)["site"] != "app.example.com" || len(sites[0].(map[string]any)["ids"].([]any)) != 2 {
		t.Fatalf("postgres sites: %+v", pg["sites"])
	}
	if m := e["mariadb"]; m["installed"] != false || m["install_hint"] == "" {
		t.Fatalf("mariadb: %+v", m)
	}
	if v := e["valkey"]; v["installed"] != true || v["active"] != false || v["kind"] != "cache" || len(v["sites"].([]any)) != 1 {
		t.Fatalf("valkey: %+v", v)
	}
	if s := e["sqlite"]; s["builtin"] != true || len(s["sites"].([]any)) != 1 {
		t.Fatalf("sqlite: %+v", s)
	}
}

func TestEngineInstallRequiresApprovalThenRunsInBackground(t *testing.T) {
	srv, mux, sess := setupDeployAPI(t)
	sock, reqs := fakeHelperOps(t, engineStatuses())
	srv.HelperSocket = sock

	status, out := engineReq(t, mux, "POST", "/api/engines/mariadb/install", sess, "")
	if status != 403 || out["approval_required"] != true || out["approval_operation"] != ipc.OpInstallMariaDB {
		t.Fatalf("no approval: %d %+v", status, out)
	}
	status, out = engineReq(t, mux, "POST", "/api/engines/mariadb/install", sess, `{"approval_id":"ap-1"}`)
	if status != 202 || out["installing"] != true {
		t.Fatalf("install: %d %+v", status, out)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case req := <-reqs:
			if req.Operation != ipc.OpInstallMariaDB {
				continue
			}
			var args ipc.InstallMariaDBArgs
			_ = json.Unmarshal(req.Args, &args)
			if args.ApprovalID != "ap-1" {
				t.Fatalf("install args: %+v", args)
			}
		case <-deadline:
			t.Fatal("helper never received InstallMariaDB")
		}
		break
	}
	for i := 0; i < 50; i++ {
		_, out = engineReq(t, mux, "GET", "/api/engines", sess, "")
		if enginesByName(t, out)["mariadb"]["installing"] == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("install never finished: %+v", enginesByName(t, out)["mariadb"])
}

func TestEngineInstallSkipsRunningEngineAndRejectsUnknown(t *testing.T) {
	srv, mux, sess := setupDeployAPI(t)
	sock, _ := fakeHelperOps(t, engineStatuses())
	srv.HelperSocket = sock
	if status, out := engineReq(t, mux, "POST", "/api/engines/postgres/install", sess, ""); status != 200 || out["already_installed"] != true {
		t.Fatalf("running engine: %d %+v", status, out)
	}
	if status, _ := engineReq(t, mux, "POST", "/api/engines/mongodb/install", sess, ""); status != 400 {
		t.Fatalf("unknown engine: %d", status)
	}
	if status, _ := engineReq(t, mux, "GET", "/api/engines", "", ""); status != 401 {
		t.Fatalf("anonymous list: %d", status)
	}
}
