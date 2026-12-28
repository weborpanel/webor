package api_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/weborpanel/webor/internal/backup"
	"github.com/weborpanel/webor/internal/helper"
	"github.com/weborpanel/webor/internal/ipc"
)

func setupBackupFileAPI(t *testing.T, results map[string]any) (*http.ServeMux, string, string, <-chan ipc.Request) {
	t.Helper()
	srv, mux, sess := setupDeployAPI(t)
	srv.StateDir = t.TempDir()
	sock, reqs := fakeHelperOps(t, results)
	srv.HelperSocket = sock
	srv.MountBackup(mux)
	return mux, sess, srv.StateDir, reqs
}

func nextOp(t *testing.T, reqs <-chan ipc.Request, op string) ipc.Request {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case req := <-reqs:
			if req.Operation == op {
				return req
			}
		case <-deadline:
			t.Fatalf("helper never received %s", op)
		}
	}
}

func TestBackupImportUploadOpenAndApprovedRestore(t *testing.T) {
	mux, sess, stateDir, reqs := setupBackupFileAPI(t, map[string]any{
		ipc.OpBackupImportOpen: helper.BackupImportResult{
			Token: "x", Hostname: "old-vps", HasPanel: true,
			Sites: []backup.ManifestSite{{Name: "shop.example.com", Type: "app"}},
		},
		ipc.OpBackupImportRestore: "restore ok",
	})

	if status, _ := engineReq(t, mux, "POST", "/api/backup/imports", sess, "PK\x03\x04 a zip file"); status != 400 {
		t.Fatalf("non-age upload: %d", status)
	}
	status, out := engineReq(t, mux, "POST", "/api/backup/imports", sess, "age-encryption.org/v1\n-> scrypt ...")
	if status != 200 {
		t.Fatalf("upload: %d %+v", status, out)
	}
	token, _ := out["token"].(string)
	if _, err := os.Stat(filepath.Join(stateDir, "backup-imports", token+".age")); err != nil {
		t.Fatalf("upload not stored: %v", err)
	}

	status, out = engineReq(t, mux, "POST", "/api/backup/imports/"+token+"/open", sess, `{"password":"pw-12345678"}`)
	if status != 200 {
		t.Fatalf("open: %d %+v", status, out)
	}
	imp, _ := out["import"].(map[string]any)
	if imp["hostname"] != "old-vps" || len(imp["sites"].([]any)) != 1 {
		t.Fatalf("import: %+v", imp)
	}
	var openArgs ipc.BackupImportOpenArgs
	_ = json.Unmarshal(nextOp(t, reqs, ipc.OpBackupImportOpen).Args, &openArgs)
	if openArgs.Token != token || openArgs.Password != "pw-12345678" {
		t.Fatalf("open args: %+v", openArgs)
	}

	body := `{"sites":["shop.example.com"]}`
	status, out = engineReq(t, mux, "POST", "/api/backup/imports/"+token+"/restore", sess, body)
	if status != 403 || out["approval_operation"] != ipc.OpBackupImportRestore {
		t.Fatalf("restore without approval: %d %+v", status, out)
	}
	if args, _ := out["approval_args"].(map[string]any); args["token"] != token {
		t.Fatalf("approval args: %+v", out["approval_args"])
	}

	status, out = engineReq(t, mux, "POST", "/api/backup/imports/"+token+"/restore", sess, `{"sites":["shop.example.com"],"approval_id":"ap-9"}`)
	if status != 200 {
		t.Fatalf("restore: %d %+v", status, out)
	}
	var restoreArgs ipc.BackupImportRestoreArgs
	_ = json.Unmarshal(nextOp(t, reqs, ipc.OpBackupImportRestore).Args, &restoreArgs)
	if restoreArgs.Token != token || restoreArgs.ApprovalID != "ap-9" || len(restoreArgs.Sites) != 1 {
		t.Fatalf("restore args: %+v", restoreArgs)
	}
}

func TestBackupDownloadsRequirePassword(t *testing.T) {
	mux, sess, _, _ := setupBackupFileAPI(t, map[string]any{})
	if status, out := engineReq(t, mux, "POST", "/api/backup/file", sess, `{"password":"short"}`); status != 400 {
		t.Fatalf("file short password: %d %+v", status, out)
	}
	if status, out := engineReq(t, mux, "POST", "/api/backup/download", sess, `{"snapshot_id":"abcdef12","all":true}`); status != 400 {
		t.Fatalf("snapshot download without password: %d %+v", status, out)
	}
	if status, _ := engineReq(t, mux, "POST", "/api/backup/imports/not-a-token/open", sess, `{"password":"x"}`); status != 400 {
		t.Fatalf("bad token: %d", status)
	}
	if status, _ := engineReq(t, mux, "POST", "/api/backup/imports", "", "age-encryption.org/v1\n"); status != 401 {
		t.Fatalf("anonymous upload: %d", status)
	}
}
