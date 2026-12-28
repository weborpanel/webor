package api

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/weborpanel/webor/internal/helper"
	"github.com/weborpanel/webor/internal/ipc"
)

const (
	maxBackupUploadBytes   = 50 << 30
	backupFileIPCTimeout   = 35 * time.Minute
	backupImportIPCTimeout = 50 * time.Minute
)

// ageHeader starts every age-encrypted file, which is what backup files are.
var ageHeader = []byte("age-encryption.org/v1\n")

var backupTokenRE = regexp.MustCompile(`^[a-f0-9]{32}$`)

func (s *Server) mountBackupFileRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/backup/file", s.handleBackupFile)
	mux.HandleFunc("POST /api/backup/imports", s.handleBackupImportUpload)
	mux.HandleFunc("POST /api/backup/imports/{token}/open", s.handleBackupImportOpen)
	mux.HandleFunc("POST /api/backup/imports/{token}/restore", s.handleBackupImportRestore)
	mux.HandleFunc("DELETE /api/backup/imports/{token}", s.handleBackupImportDiscard)
}

func (s *Server) backupImportDir() string {
	return filepath.Join(s.stateDir(), "backup-imports")
}

// handleBackupFile builds an encrypted backup file from the live server; no S3 needed.
func (s *Server) handleBackupFile(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, 400, "invalid json")
		return
	}
	args := ipc.BackupExportFileArgs{ConfigPath: s.configPath(), Password: body.Password}
	if err := ipc.ValidateBackupExportFileArgs(args); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if s.HelperSocket == "" {
		s.writeErr(w, 503, "helper socket required for backup files")
		return
	}
	var res helper.BackupExportResult
	if err := s.helperJSON(ipc.OpBackupExportFile, args, &res, backupFileIPCTimeout); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{
		"ok": true, "token": res.Token, "filename": res.Filename, "bytes": res.Bytes,
	})
}

// handleBackupImportUpload stores a raw backup file body for the helper to open.
func (s *Server) handleBackupImportUpload(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	br := bufio.NewReader(http.MaxBytesReader(w, r.Body, maxBackupUploadBytes))
	head, _ := br.Peek(len(ageHeader))
	if !bytes.Equal(head, ageHeader) {
		s.writeErr(w, 400, "not a Webor backup file (expected a "+helper.BackupFileExt+" download)")
		return
	}
	dir := s.backupImportDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	token := hex.EncodeToString(b[:])
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	n, copyErr := io.Copy(tmp, br)
	closeErr := tmp.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		_ = os.Remove(tmp.Name())
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			s.writeErr(w, 413, "backup file is larger than 50 GiB")
			return
		}
		s.writeErr(w, 400, "upload failed: "+err.Error())
		return
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, token+".age")); err != nil {
		_ = os.Remove(tmp.Name())
		s.writeErr(w, 500, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "token": token, "bytes": n})
}

func (s *Server) importToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	token := strings.TrimSpace(r.PathValue("token"))
	if !backupTokenRE.MatchString(token) {
		s.writeErr(w, 400, "invalid token")
		return "", false
	}
	if s.HelperSocket == "" {
		s.writeErr(w, 503, "helper socket required to restore backup files")
		return "", false
	}
	return token, true
}

func (s *Server) handleBackupImportOpen(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	token, ok := s.importToken(w, r)
	if !ok {
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, 400, "invalid json")
		return
	}
	var res helper.BackupImportResult
	err := s.helperJSON(ipc.OpBackupImportOpen, ipc.BackupImportOpenArgs{Token: token, Password: body.Password}, &res, backupImportIPCTimeout)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "import": res})
}

func (s *Server) handleBackupImportRestore(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	token, ok := s.importToken(w, r)
	if !ok {
		return
	}
	var body struct {
		Sites        []string `json:"sites"`
		IncludePanel bool     `json:"include_panel"`
		ApprovalID   string   `json:"approval_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, 400, "invalid json")
		return
	}
	if body.Sites == nil {
		body.Sites = []string{}
	}
	if len(body.Sites) == 0 && !body.IncludePanel {
		s.writeErr(w, 400, "select at least one site or panel state")
		return
	}
	if strings.TrimSpace(body.ApprovalID) == "" {
		s.writeJSON(w, 403, map[string]any{
			"ok":                 false,
			"error":              "root approval required to restore a backup file",
			"approval_required":  true,
			"approval_operation": ipc.OpBackupImportRestore,
			"approval_args": map[string]any{
				"token": token, "sites": body.Sites, "include_panel": body.IncludePanel,
			},
			"hint": "Request approval, then: sudo wbr approve <id>",
		})
		return
	}
	args := ipc.BackupImportRestoreArgs{
		ConfigPath:   s.configPath(),
		StateDir:     s.stateDir(),
		Token:        token,
		Sites:        body.Sites,
		IncludePanel: body.IncludePanel,
		ApprovalID:   body.ApprovalID,
	}
	if err := s.helperJSON(ipc.OpBackupImportRestore, args, nil, backupImportIPCTimeout); err != nil {
		s.writeJSON(w, 400, map[string]any{
			"ok": false, "error": err.Error(), "approval_operation": ipc.OpBackupImportRestore,
		})
		return
	}
	out := map[string]any{"ok": true}
	if warn := s.reconcileAfterBackupRestore(); warn != "" {
		out["warning"] = warn
	}
	s.writeJSON(w, 200, out)
}

func (s *Server) handleBackupImportDiscard(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	token, ok := s.importToken(w, r)
	if !ok {
		return
	}
	if err := s.helperJSON(ipc.OpBackupImportDiscard, ipc.BackupImportDiscardArgs{Token: token}, nil, time.Minute); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true})
}
