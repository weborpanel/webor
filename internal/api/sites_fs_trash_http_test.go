package api_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weborpanel/webor/internal/api"
	"github.com/weborpanel/webor/internal/auth"
	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/sites"
)

type fsEnv struct {
	t       *testing.T
	ts      *httptest.Server
	sess    string
	acct    *auth.Account
	uploads string
}

func newFSEnv(t *testing.T) *fsEnv {
	t.Helper()
	prev := sites.RootDir
	t.Cleanup(func() { sites.RootDir = prev })
	sites.RootDir = t.TempDir()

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
	uploads := t.TempDir()
	srv := &api.Server{Account: acct, ConfigPath: filepath.Join(dir, "config.yaml"), StateDir: dir, UploadsDir: uploads}
	mux := http.NewServeMux()
	srv.MountSites(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	e := &fsEnv{t: t, ts: ts, sess: sess, acct: acct, uploads: uploads}
	if code, out := e.do("POST", "/api/sites", `{"name":"example.com","type":"static"}`, e.sess); code != 200 {
		t.Fatalf("add site: %d %v", code, out)
	}
	if err := sites.EnsureTreeDir("example.com", sites.TreePublic); err != nil {
		t.Fatal(err)
	}
	return e
}

// do sends a request. authz is a session cookie value, or "Bearer ..." for tokens.
func (e *fsEnv) do(method, path, body, authz string) (int, map[string]any) {
	e.t.Helper()
	resp := e.raw(method, path, body, authz)
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (e *fsEnv) raw(method, path, body, authz string) *http.Response {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.ts.URL+path, bytes.NewBufferString(body))
	switch {
	case strings.HasPrefix(authz, "Bearer "):
		req.Header.Set("Authorization", authz)
	case authz != "":
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: authz})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

func (e *fsEnv) put(rel, content string) string {
	e.t.Helper()
	p := filepath.Join(sites.Public("example.com"), rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func present(p string) bool { _, err := os.Lstat(p); return err == nil }

func (e *fsEnv) deployToken(scopes []string) string {
	e.t.Helper()
	plain, _, err := e.acct.CreateDeployToken("example.com", "ci", scopes, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return "Bearer " + plain
}

func trashIDs(t *testing.T, out map[string]any) []string {
	t.Helper()
	var ids []string
	for _, it := range out["items"].([]any) {
		ids = append(ids, it.(map[string]any)["id"].(string))
	}
	return ids
}

func TestFSTrashRoutesRequireAuth(t *testing.T) {
	e := newFSEnv(t)
	for _, c := range [][2]string{
		{"POST", "/api/sites/example.com/fs/delete-batch"},
		{"GET", "/api/sites/example.com/fs/trash"},
		{"POST", "/api/sites/example.com/fs/trash/restore"},
		{"POST", "/api/sites/example.com/fs/trash/purge"},
		{"POST", "/api/sites/example.com/fs/trash/empty"},
		{"POST", "/api/sites/example.com/fs/archive"},
		{"GET", "/api/sites/example.com/fs/archive/" + strings.Repeat("a", 32)},
	} {
		if code, _ := e.do(c[0], c[1], "{}", ""); code != 401 {
			t.Errorf("%s %s unauthenticated: %d", c[0], c[1], code)
		}
	}
}

func TestFSDeleteBatchTrashRestorePurge(t *testing.T) {
	e := newFSEnv(t)
	a := e.put("a.txt", "aaa")
	b := e.put("sub/b.txt", "bbb")
	e.put("keep.txt", "k")

	code, out := e.do("POST", "/api/sites/example.com/fs/delete-batch",
		`{"tree":"public","paths":["a.txt","sub","nope.txt"],"recursive":true}`, e.sess)
	if code != 200 || out["trashed"] != true || out["succeeded"] != float64(2) || out["failed"] != float64(1) {
		t.Fatalf("batch: %d %v", code, out)
	}
	if present(a) || present(b) || !present(filepath.Join(sites.Public("example.com"), "keep.txt")) {
		t.Fatal("wrong files removed")
	}

	_, list := e.do("GET", "/api/sites/example.com/fs/trash", "", e.sess)
	ids := trashIDs(t, list)
	if len(ids) != 2 || list["retention_days"] != float64(30) {
		t.Fatalf("list: %v", list)
	}

	// Restore both.
	body, _ := json.Marshal(map[string]any{"ids": ids})
	code, out = e.do("POST", "/api/sites/example.com/fs/trash/restore", string(body), e.sess)
	if code != 200 || out["succeeded"] != float64(2) {
		t.Fatalf("restore: %d %v", code, out)
	}
	if !present(a) || !present(b) {
		t.Fatal("not restored")
	}

	// Trash again then purge one and empty the rest.
	e.do("POST", "/api/sites/example.com/fs/delete-batch", `{"tree":"public","paths":["a.txt","sub"],"recursive":true}`, e.sess)
	_, list = e.do("GET", "/api/sites/example.com/fs/trash", "", e.sess)
	ids = trashIDs(t, list)
	body, _ = json.Marshal(map[string]any{"ids": ids[:1]})
	if code, out = e.do("POST", "/api/sites/example.com/fs/trash/purge", string(body), e.sess); code != 200 {
		t.Fatalf("purge: %d %v", code, out)
	}
	code, out = e.do("POST", "/api/sites/example.com/fs/trash/empty", "", e.sess)
	if code != 200 || out["removed"] != float64(1) {
		t.Fatalf("empty: %d %v", code, out)
	}
	_, list = e.do("GET", "/api/sites/example.com/fs/trash", "", e.sess)
	if len(trashIDs(t, list)) != 0 {
		t.Fatalf("trash should be empty: %v", list)
	}
}

func TestFSDeleteDefaultsToTrashAndPermanentBypasses(t *testing.T) {
	e := newFSEnv(t)
	e.put("a.txt", "a")
	e.put("b.txt", "b")

	code, out := e.do("DELETE", "/api/sites/example.com/fs?tree=public&path=a.txt", "", e.sess)
	if code != 200 || out["trashed"] != true || out["id"] == "" {
		t.Fatalf("delete: %d %v", code, out)
	}
	code, out = e.do("DELETE", "/api/sites/example.com/fs?tree=public&path=b.txt&permanent=1", "", e.sess)
	if code != 200 || out["trashed"] != false {
		t.Fatalf("permanent: %d %v", code, out)
	}
	_, list := e.do("GET", "/api/sites/example.com/fs/trash", "", e.sess)
	if len(trashIDs(t, list)) != 1 {
		t.Fatalf("only the default delete should be in trash: %v", list)
	}
	// Non-recursive delete of a non-empty dir still fails and leaves it alone.
	f := e.put("dir/x.txt", "x")
	if code, _ = e.do("DELETE", "/api/sites/example.com/fs?tree=public&path=dir", "", e.sess); code != 400 {
		t.Fatalf("non-empty dir without recursive: %d", code)
	}
	if !present(f) {
		t.Fatal("dir must remain")
	}
}

func TestFSLogsTreeStaysPermanent(t *testing.T) {
	e := newFSEnv(t)
	if err := sites.EnsureTreeDir("example.com", sites.TreeLogs); err != nil {
		t.Fatal(err)
	}
	lp := filepath.Join(sites.Logs("example.com"), "access.log")
	if err := os.WriteFile(lp, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := e.do("POST", "/api/sites/example.com/fs/delete-batch", `{"tree":"logs","paths":["access.log"]}`, e.sess)
	if code != 200 || out["trashed"] != false || present(lp) {
		t.Fatalf("logs delete: %d %v", code, out)
	}
	_, list := e.do("GET", "/api/sites/example.com/fs/trash", "", e.sess)
	if len(trashIDs(t, list)) != 0 {
		t.Fatal("logs must not reach trash")
	}
}

func TestFSDeployTokenCanTrashAndRestoreButNotPurge(t *testing.T) {
	e := newFSEnv(t)
	tok := e.deployToken(auth.AllDeployScopes)
	e.put("a.txt", "a")
	e.put("b.txt", "b")

	code, out := e.do("POST", "/api/sites/example.com/fs/delete-batch", `{"tree":"public","paths":["a.txt"]}`, tok)
	if code != 200 || out["trashed"] != true {
		t.Fatalf("token trash: %d %v", code, out)
	}
	// permanent delete, purge and empty are admin-only.
	if code, _ = e.do("POST", "/api/sites/example.com/fs/delete-batch", `{"tree":"public","paths":["b.txt"],"permanent":true}`, tok); code != 403 {
		t.Fatalf("token permanent delete: %d", code)
	}
	if code, _ = e.do("DELETE", "/api/sites/example.com/fs?tree=public&path=b.txt&permanent=1", "", tok); code != 403 {
		t.Fatalf("token DELETE permanent: %d", code)
	}
	_, list := e.do("GET", "/api/sites/example.com/fs/trash", "", tok)
	ids := trashIDs(t, list)
	body, _ := json.Marshal(map[string]any{"ids": ids})
	if code, _ = e.do("POST", "/api/sites/example.com/fs/trash/purge", string(body), tok); code != 403 {
		t.Fatalf("token purge: %d", code)
	}
	if code, _ = e.do("POST", "/api/sites/example.com/fs/trash/empty", "", tok); code != 403 {
		t.Fatalf("token empty: %d", code)
	}
	if code, out = e.do("POST", "/api/sites/example.com/fs/trash/restore", string(body), tok); code != 200 {
		t.Fatalf("token restore: %d %v", code, out)
	}
	// A token without the files scope gets nothing.
	noFiles := e.deployToken([]string{auth.ScopeDeploy})
	if code, _ = e.do("GET", "/api/sites/example.com/fs/trash", "", noFiles); code != 403 {
		t.Fatalf("scope check: %d", code)
	}
}

func TestFSDeleteBatchValidation(t *testing.T) {
	e := newFSEnv(t)
	for name, body := range map[string]string{
		"no paths":   `{"tree":"public","paths":[]}`,
		"empty path": `{"tree":"public","paths":[""]}`,
		"bad tree":   `{"tree":"data","paths":["a"]}`,
		"bad json":   `nope`,
	} {
		if code, _ := e.do("POST", "/api/sites/example.com/fs/delete-batch", body, e.sess); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	// Traversal is reported per item and fails the whole batch (nothing succeeded).
	code, out := e.do("POST", "/api/sites/example.com/fs/delete-batch", `{"tree":"public","paths":["../../etc/passwd"]}`, e.sess)
	if code != 400 || out["failed"] != float64(1) {
		t.Fatalf("traversal: %d %v", code, out)
	}
	many := make([]string, 1001)
	for i := range many {
		many[i] = "f"
	}
	raw, _ := json.Marshal(map[string]any{"tree": "public", "paths": many})
	if code, _ := e.do("POST", "/api/sites/example.com/fs/delete-batch", string(raw), e.sess); code != 400 {
		t.Fatalf("over cap: %d", code)
	}
	if code, _ := e.do("POST", "/api/sites/example.com/fs/trash/restore", `{"ids":["../x"]}`, e.sess); code != 400 {
		t.Fatalf("bad id: %d", code)
	}
}

func TestFSArchiveCreateAndDownload(t *testing.T) {
	e := newFSEnv(t)
	e.put("docs/a.txt", "hello")
	e.put("docs/sub/b.txt", "world")
	e.put("top.txt", "top")

	code, out := e.do("POST", "/api/sites/example.com/fs/archive", `{"tree":"public","dir":"","names":["docs","top.txt"]}`, e.sess)
	if code != 200 || out["ok"] != true {
		t.Fatalf("archive: %d %v", code, out)
	}
	token := out["token"].(string)
	if out["filename"] != "public.zip" || out["size"].(float64) <= 0 {
		t.Fatalf("meta: %v", out)
	}

	resp := e.raw("GET", "/api/sites/example.com/fs/archive/"+token+"?filename=my%22files.zip", "", e.sess)
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("download: %d %v", resp.StatusCode, resp.Header)
	}
	cd := resp.Header.Get("Content-Disposition")
	if !strings.HasPrefix(cd, "attachment;") || strings.Count(cd, `"`) != 2 {
		t.Fatalf("content-disposition not sanitized: %q", cd)
	}
	data, _ := io.ReadAll(resp.Body)
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if strings.Join(names, ",") != "docs/,docs/a.txt,docs/sub/,docs/sub/b.txt,top.txt" {
		t.Fatalf("zip entries: %v", names)
	}

	// One-shot: staging file is removed after download.
	if code, _ := e.do("GET", "/api/sites/example.com/fs/archive/"+token, "", e.sess); code != 404 {
		t.Fatalf("second download: %d", code)
	}
	ents, _ := os.ReadDir(filepath.Join(e.uploads, "example.com"))
	if len(ents) != 0 {
		t.Fatalf("staging left behind: %v", ents)
	}
}

func TestFSArchiveValidation(t *testing.T) {
	e := newFSEnv(t)
	e.put("a.txt", "a")
	for name, body := range map[string]string{
		"no names":  `{"tree":"public","names":[]}`,
		"traversal": `{"tree":"public","names":["../a.txt"]}`,
		"slash":     `{"tree":"public","names":["x/a.txt"]}`,
		"bad dir":   `{"tree":"public","dir":"../..","names":["a.txt"]}`,
		"bad tree":  `{"tree":"data","names":["a.txt"]}`,
	} {
		if code, _ := e.do("POST", "/api/sites/example.com/fs/archive", body, e.sess); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	for _, tok := range []string{"short", "../../etc/passwd", strings.Repeat("Z", 32)} {
		if code, _ := e.do("GET", "/api/sites/example.com/fs/archive/"+tok, "", e.sess); code != 400 && code != 404 {
			t.Errorf("token %q: %d", tok, code)
		}
	}
	// A token for another site's staging dir is never reachable: path is bound to {name}.
	other := filepath.Join(e.uploads, "other.com")
	_ = os.MkdirAll(other, 0o755)
	tok := strings.Repeat("a", 32)
	_ = os.WriteFile(filepath.Join(other, "zip-"+tok+".zip"), []byte("x"), 0o644)
	if code, _ := e.do("GET", "/api/sites/example.com/fs/archive/"+tok, "", e.sess); code != 404 {
		t.Fatalf("cross-site token: %d", code)
	}
}
