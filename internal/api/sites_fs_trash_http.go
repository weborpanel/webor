package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/weborpanel/webor/internal/audit"
	"github.com/weborpanel/webor/internal/helper"
	"github.com/weborpanel/webor/internal/ipc"
)

const (
	maxFSBatch      = helper.MaxTrashBatch
	zipIPCTimeout   = 10 * time.Minute
	trashIPCTimeout = 2 * time.Minute
)

func (s *Server) mountFSTrashRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/sites/{name}/fs/delete-batch", s.handleFSDeleteBatch)
	mux.HandleFunc("GET /api/sites/{name}/fs/trash", s.handleFSTrashList)
	mux.HandleFunc("POST /api/sites/{name}/fs/trash/restore", s.handleFSTrashRestore)
	mux.HandleFunc("POST /api/sites/{name}/fs/trash/purge", s.handleFSTrashPurge)
	mux.HandleFunc("POST /api/sites/{name}/fs/trash/empty", s.handleFSTrashEmpty)
	mux.HandleFunc("POST /api/sites/{name}/fs/archive", s.handleFSArchiveCreate)
	mux.HandleFunc("GET /api/sites/{name}/fs/archive/{token}", s.handleFSArchiveDownload)
}

// ---- helper plumbing (IPC in production, in-process in dev/tests) ----

func (s *Server) helperJSON(op string, args any, out any, timeout time.Duration) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	resp, err := ipc.CallTimeout(s.HelperSocket, ipc.Request{ID: "panel", Operation: op, Args: raw}, timeout)
	if err != nil {
		return err
	}
	if !resp.OK {
		return fmt.Errorf("%s", resp.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal([]byte(resp.Message), out)
}

func (s *Server) trashPaths(domain, tree string, paths []string, recursive bool) ([]helper.TrashResult, error) {
	if s.HelperSocket != "" {
		var out []helper.TrashResult
		err := s.helperJSON(ipc.OpTrashTreePaths, ipc.TrashTreePathsArgs{Domain: domain, Tree: tree, Paths: paths, Recursive: recursive}, &out, trashIPCTimeout)
		return out, err
	}
	return s.ops().TrashTreePaths(domain, tree, paths, recursive)
}

func (s *Server) listTrash(domain string) ([]helper.TrashItem, error) {
	if s.HelperSocket != "" {
		var out []helper.TrashItem
		err := s.helperJSON(ipc.OpListTrash, ipc.ListTrashArgs{Domain: domain}, &out, trashIPCTimeout)
		return out, err
	}
	return s.ops().ListTrash(domain)
}

func (s *Server) restoreTrash(domain string, ids []string) ([]helper.TrashResult, error) {
	if s.HelperSocket != "" {
		var out []helper.TrashResult
		err := s.helperJSON(ipc.OpRestoreTrash, ipc.TrashIDsArgs{Domain: domain, IDs: ids}, &out, trashIPCTimeout)
		return out, err
	}
	return s.ops().RestoreTrash(domain, ids)
}

func (s *Server) purgeTrash(domain string, ids []string) ([]helper.TrashResult, error) {
	if s.HelperSocket != "" {
		var out []helper.TrashResult
		err := s.helperJSON(ipc.OpPurgeTrash, ipc.TrashIDsArgs{Domain: domain, IDs: ids}, &out, trashIPCTimeout)
		return out, err
	}
	return s.ops().PurgeTrash(domain, ids)
}

func (s *Server) emptyTrash(domain string) (int, error) {
	if s.HelperSocket != "" {
		var out struct {
			Removed int `json:"removed"`
		}
		err := s.helperJSON(ipc.OpEmptyTrash, ipc.ListTrashArgs{Domain: domain}, &out, trashIPCTimeout)
		return out.Removed, err
	}
	return s.ops().EmptyTrash(domain)
}

func (s *Server) zipPaths(domain, tree, dir string, names []string) (helper.ZipResult, error) {
	if s.HelperSocket != "" {
		var out helper.ZipResult
		err := s.helperJSON(ipc.OpZipTreePaths, ipc.ZipTreePathsArgs{Domain: domain, Tree: tree, Dir: dir, Names: names}, &out, zipIPCTimeout)
		return out, err
	}
	return s.ops().ZipTreePaths(domain, tree, dir, names, s.uploadsRoot())
}

// ---- authorization ----

// isAdminCaller is true for an admin session or CLI bearer (not a deploy token).
func (s *Server) isAdminCaller(r *http.Request) bool {
	return s.sessionOK(r) != nil || s.cliOK(r)
}

// requireFSAdmin gates destructive, unrecoverable operations: deploy tokens may
// trash and restore, but only an admin session or CLI may delete forever.
func (s *Server) requireFSAdmin(w http.ResponseWriter, r *http.Request) bool {
	if s.isAdminCaller(r) {
		return true
	}
	s.writeErr(w, 403, "deploy tokens cannot delete permanently; use an admin session or CLI")
	return false
}

func (s *Server) auditActor(r *http.Request) string {
	switch {
	case s.sessionOK(r) != nil:
		return "panel"
	case s.cliOK(r):
		return "cli"
	default:
		return "deploy-token"
	}
}

// auditFS records a file-manager event (best effort).
func (s *Server) auditFS(r *http.Request, op, site string, args map[string]any, result string) {
	if args == nil {
		args = map[string]any{}
	}
	args["site"] = site
	s.auditEvent(r, op, args, result)
}

// auditEvent appends to the hash-chained audit log (best effort).
func (s *Server) auditEvent(r *http.Request, op string, args map[string]any, result string) {
	if s.Account == nil || s.Account.DB == nil {
		return
	}
	if args == nil {
		args = map[string]any{}
	}
	_ = (&audit.Logger{DB: s.Account.DB}).Append(s.auditActor(r), op, args, result)
}

func countOK(results []helper.TrashResult) (ok int, firstErr string) {
	for _, r := range results {
		if r.OK {
			ok++
		} else if firstErr == "" {
			if r.Path != "" {
				firstErr = r.Path + ": " + r.Error
			} else {
				firstErr = r.Error
			}
		}
	}
	return ok, firstErr
}

// writeBatch maps partial/total failure to an HTTP status: 200 when anything
// succeeded (per-item results explain the rest), 400 when nothing did.
func writeBatch(s *Server, w http.ResponseWriter, extra map[string]any, results []helper.TrashResult) {
	ok, firstErr := countOK(results)
	failed := len(results) - ok
	extra["ok"] = failed == 0
	extra["succeeded"] = ok
	extra["failed"] = failed
	extra["results"] = results
	status := 200
	if ok == 0 && len(results) > 0 {
		status = 400
		extra["error"] = firstErr
	}
	s.writeJSON(w, status, extra)
}

func (s *Server) fsSiteGuard(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if name == "" {
		s.writeErr(w, 400, "site name required")
		return "", false
	}
	if !s.requireSiteScope(w, r, name, "files") {
		return "", false
	}
	if _, ok := s.requireSiteName(w, r); !ok {
		return "", false
	}
	return name, true
}

// ---- delete (single + batch) ----

// deletePermanentlyAllowed enforces: permanent delete on trashable trees is admin-only.
func (s *Server) deletePermanentlyAllowed(w http.ResponseWriter, r *http.Request, tree string) bool {
	if !helper.TrashSupportsTree(tree) {
		return true // logs: always permanent, as before
	}
	return s.requireFSAdmin(w, r)
}

func (s *Server) handleFSDeleteBatch(w http.ResponseWriter, r *http.Request) {
	name, ok := s.fsSiteGuard(w, r)
	if !ok {
		return
	}
	var body struct {
		Tree      string   `json:"tree"`
		Paths     []string `json:"paths"`
		Recursive bool     `json:"recursive"`
		Permanent bool     `json:"permanent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, 400, "invalid JSON body")
		return
	}
	tree, err := parseFSTree(body.Tree)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	paths := make([]string, 0, len(body.Paths))
	for _, p := range body.Paths {
		p = strings.TrimSpace(p)
		if p == "" {
			s.writeErr(w, 400, "empty path")
			return
		}
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		s.writeErr(w, 400, "paths is required")
		return
	}
	if len(paths) > maxFSBatch {
		s.writeErr(w, 400, fmt.Sprintf("too many paths (max %d)", maxFSBatch))
		return
	}
	s.runDelete(w, r, name, tree, paths, body.Recursive, body.Permanent)
}

// runDelete trashes (default) or permanently deletes paths and writes the batch response.
func (s *Server) runDelete(w http.ResponseWriter, r *http.Request, name, tree string, paths []string, recursive, permanent bool) {
	toTrash := !permanent && helper.TrashSupportsTree(tree)
	if !toTrash && !s.deletePermanentlyAllowed(w, r, tree) {
		return
	}
	if toTrash {
		results, err := s.trashPaths(name, tree, paths, recursive)
		if err != nil {
			s.writeErr(w, 400, err.Error())
			return
		}
		ok, _ := countOK(results)
		s.auditFS(r, "FSTrash", name, map[string]any{"tree": tree, "paths": paths}, fmt.Sprintf("ok %d/%d", ok, len(results)))
		writeBatch(s, w, map[string]any{"tree": tree, "trashed": true}, results)
		return
	}
	results := make([]helper.TrashResult, 0, len(paths))
	for _, p := range paths {
		res := helper.TrashResult{Path: p, Tree: tree}
		if err := s.deleteTreePath(name, tree, p, recursive); err != nil {
			res.Error = err.Error()
		} else {
			res.OK = true
		}
		results = append(results, res)
	}
	ok, _ := countOK(results)
	s.auditFS(r, "FSDeletePermanent", name, map[string]any{"tree": tree, "paths": paths}, fmt.Sprintf("ok %d/%d", ok, len(results)))
	writeBatch(s, w, map[string]any{"tree": tree, "trashed": false}, results)
}

// ---- trash management ----

func (s *Server) handleFSTrashList(w http.ResponseWriter, r *http.Request) {
	name, ok := s.fsSiteGuard(w, r)
	if !ok {
		return
	}
	items, err := s.listTrash(name)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if items == nil {
		items = []helper.TrashItem{}
	}
	var total int64
	for _, it := range items {
		total += it.Size
	}
	s.writeJSON(w, 200, map[string]any{
		"ok":             true,
		"items":          items,
		"total_bytes":    total,
		"max_bytes":      helper.DefaultTrashMaxBytes,
		"retention_days": int(helper.TrashRetention / (24 * time.Hour)),
	})
}

func decodeIDs(w http.ResponseWriter, s *Server, r *http.Request) ([]string, bool) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, 400, "invalid JSON body")
		return nil, false
	}
	if len(body.IDs) == 0 {
		s.writeErr(w, 400, "ids is required")
		return nil, false
	}
	if len(body.IDs) > maxFSBatch {
		s.writeErr(w, 400, fmt.Sprintf("too many ids (max %d)", maxFSBatch))
		return nil, false
	}
	for _, id := range body.IDs {
		if !helper.ValidTrashID(id) {
			s.writeErr(w, 400, "invalid trash id")
			return nil, false
		}
	}
	return body.IDs, true
}

func (s *Server) handleFSTrashRestore(w http.ResponseWriter, r *http.Request) {
	name, ok := s.fsSiteGuard(w, r)
	if !ok {
		return
	}
	ids, ok := decodeIDs(w, s, r)
	if !ok {
		return
	}
	results, err := s.restoreTrash(name, ids)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	n, _ := countOK(results)
	s.auditFS(r, "FSRestore", name, map[string]any{"ids": ids}, fmt.Sprintf("ok %d/%d", n, len(results)))
	writeBatch(s, w, map[string]any{}, results)
}

func (s *Server) handleFSTrashPurge(w http.ResponseWriter, r *http.Request) {
	name, ok := s.fsSiteGuard(w, r)
	if !ok {
		return
	}
	if !s.requireFSAdmin(w, r) {
		return
	}
	ids, ok := decodeIDs(w, s, r)
	if !ok {
		return
	}
	results, err := s.purgeTrash(name, ids)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	n, _ := countOK(results)
	s.auditFS(r, "FSPurge", name, map[string]any{"ids": ids}, fmt.Sprintf("ok %d/%d", n, len(results)))
	writeBatch(s, w, map[string]any{}, results)
}

func (s *Server) handleFSTrashEmpty(w http.ResponseWriter, r *http.Request) {
	name, ok := s.fsSiteGuard(w, r)
	if !ok {
		return
	}
	if !s.requireFSAdmin(w, r) {
		return
	}
	n, err := s.emptyTrash(name)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.auditFS(r, "FSEmptyTrash", name, nil, fmt.Sprintf("ok removed %d", n))
	s.writeJSON(w, 200, map[string]any{"ok": true, "removed": n})
}

// ---- bulk zip download ----

func (s *Server) handleFSArchiveCreate(w http.ResponseWriter, r *http.Request) {
	name, ok := s.fsSiteGuard(w, r)
	if !ok {
		return
	}
	var body struct {
		Tree  string   `json:"tree"`
		Dir   string   `json:"dir"`
		Names []string `json:"names"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, 400, "invalid JSON body")
		return
	}
	tree, err := parseFSTree(body.Tree)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if len(body.Names) == 0 {
		s.writeErr(w, 400, "names is required")
		return
	}
	if len(body.Names) > helper.MaxZipNames {
		s.writeErr(w, 400, fmt.Sprintf("too many items (max %d)", helper.MaxZipNames))
		return
	}
	res, err := s.zipPaths(name, tree, strings.TrimSpace(body.Dir), body.Names)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{
		"ok": true, "tree": tree, "token": res.Token, "filename": res.Filename, "size": res.Size,
	})
}

// safeDownloadName strips path separators, quotes and control characters.
func safeDownloadName(raw string) string {
	raw = filepath.Base(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	var b strings.Builder
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || r == '"' || r == '/' || r == '\\' {
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == "." || out == ".." {
		return "download.zip"
	}
	if !strings.HasSuffix(strings.ToLower(out), ".zip") {
		out += ".zip"
	}
	return out
}

func (s *Server) handleFSArchiveDownload(w http.ResponseWriter, r *http.Request) {
	name, ok := s.fsSiteGuard(w, r)
	if !ok {
		return
	}
	token := r.PathValue("token")
	if !helper.ValidZipToken(token) {
		s.writeErr(w, 400, "invalid archive token")
		return
	}
	path := filepath.Join(s.uploadsRoot(), name, helper.ZipStagedName(token))
	f, err := os.Open(path)
	if err != nil {
		s.writeErr(w, 404, "archive not found or already downloaded")
		return
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(path)
	}()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		s.writeErr(w, 404, "archive not found")
		return
	}
	fname := safeDownloadName(r.URL.Query().Get("filename"))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, fname))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, fname, st.ModTime(), f)
}
