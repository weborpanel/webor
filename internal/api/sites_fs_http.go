package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/weborpanel/webor/internal/deploy"
	"github.com/weborpanel/webor/internal/helper"
	"github.com/weborpanel/webor/internal/ipc"
	"github.com/weborpanel/webor/internal/sites"
)

func parseFSTree(raw string) (string, error) {
	return sites.NormalizeTree(raw)
}

func requireFSWriteTree(w http.ResponseWriter, s *Server, tree string) bool {
	if sites.TreeAllowsWrite(tree) {
		return true
	}
	s.writeErr(w, 400, fmt.Sprintf("tree %q is read-only (delete allowed)", tree))
	return false
}

const (
	maxPublicFileBytes = 32 * 1024 * 1024
	// Panel text editor cap (textarea + JSON round-trip).
	maxPublicEditBytes = 1 * 1024 * 1024
)

func (s *Server) mountFSRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sites/{name}/fs", s.handleFSList)
	mux.HandleFunc("DELETE /api/sites/{name}/fs", s.handleFSDelete)
	mux.HandleFunc("POST /api/sites/{name}/fs/mkdir", s.handleFSMkdir)
	mux.HandleFunc("POST /api/sites/{name}/fs/rename", s.handleFSRename)
	mux.HandleFunc("POST /api/sites/{name}/fs/copy", s.handleFSCopy)
	mux.HandleFunc("POST /api/sites/{name}/fs/move", s.handleFSMove)
	mux.HandleFunc("GET /api/sites/{name}/fs/raw", s.handleFSRaw)
	mux.HandleFunc("GET /api/sites/{name}/fs/content", s.handleFSContentGet)
	mux.HandleFunc("PUT /api/sites/{name}/fs/content", s.handleFSContentPut)
	mux.HandleFunc("POST /api/sites/{name}/fs/upload", s.handleFSUpload)
	mux.HandleFunc("POST /api/sites/{name}/fs/extract", s.handleFSExtract)
	s.mountFSTrashRoutes(mux)
}

func (s *Server) requireSiteName(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if name == "" {
		s.writeErr(w, 400, "site name required")
		return "", false
	}
	sitesMu.Lock()
	_, site, err := s.findSite(name)
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return "", false
	}
	if site == nil {
		s.writeErr(w, 404, "site not found")
		return "", false
	}
	return name, true
}

func (s *Server) handleFSList(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if name == "" {
		s.writeErr(w, 400, "site name required")
		return
	}
	if !s.requireSiteScope(w, r, name, "files") {
		return
	}
	if _, ok := s.requireSiteName(w, r); !ok {
		return
	}
	tree, err := parseFSTree(r.URL.Query().Get("tree"))
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	path := r.URL.Query().Get("path")
	entries, err := s.listTreeDir(name, tree, path)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "tree": tree, "path": path, "entries": entries})
}

func (s *Server) handleFSDelete(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if name == "" {
		s.writeErr(w, 400, "site name required")
		return
	}
	if !s.requireSiteScope(w, r, name, "files") {
		return
	}
	if _, ok := s.requireSiteName(w, r); !ok {
		return
	}
	tree, err := parseFSTree(r.URL.Query().Get("tree"))
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	path := r.URL.Query().Get("path")
	if strings.TrimSpace(path) == "" {
		s.writeErr(w, 400, "path is required")
		return
	}
	q := r.URL.Query()
	recursive := q.Get("recursive") == "1" || q.Get("recursive") == "true"
	permanent := q.Get("permanent") == "1" || q.Get("permanent") == "true"
	// Writable trees move to trash by default; permanent=1 (admin only) or the
	// logs tree delete immediately.
	if !permanent && helper.TrashSupportsTree(tree) {
		results, err := s.trashPaths(name, tree, []string{path}, recursive)
		if err != nil {
			s.writeErr(w, 400, err.Error())
			return
		}
		if len(results) != 1 || !results[0].OK {
			msg := "delete failed"
			if len(results) == 1 {
				msg = results[0].Error
			}
			s.writeErr(w, 400, msg)
			return
		}
		s.auditFS(r, "FSTrash", name, map[string]any{"tree": tree, "paths": []string{path}}, "ok 1/1")
		s.writeJSON(w, 200, map[string]any{"ok": true, "tree": tree, "trashed": true, "id": results[0].ID})
		return
	}
	if !s.deletePermanentlyAllowed(w, r, tree) {
		return
	}
	if err := s.deleteTreePath(name, tree, path, recursive); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.auditFS(r, "FSDeletePermanent", name, map[string]any{"tree": tree, "paths": []string{path}}, "ok 1/1")
	s.writeJSON(w, 200, map[string]any{"ok": true, "tree": tree, "trashed": false})
}

func (s *Server) handleFSMkdir(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if name == "" {
		s.writeErr(w, 400, "site name required")
		return
	}
	if !s.requireSiteScope(w, r, name, "files") {
		return
	}
	if _, ok := s.requireSiteName(w, r); !ok {
		return
	}
	var body struct {
		Tree string `json:"tree"`
		Path string `json:"path"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	tree, err := parseFSTree(body.Tree)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if !requireFSWriteTree(w, s, tree) {
		return
	}
	if err := s.mkdirTree(name, tree, body.Path); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "tree": tree, "path": body.Path})
}

func (s *Server) handleFSRename(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if name == "" {
		s.writeErr(w, 400, "site name required")
		return
	}
	if !s.requireSiteScope(w, r, name, "files") {
		return
	}
	if _, ok := s.requireSiteName(w, r); !ok {
		return
	}
	var body struct {
		Tree string `json:"tree"`
		From string `json:"from"`
		To   string `json:"to"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	tree, err := parseFSTree(body.Tree)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if !requireFSWriteTree(w, s, tree) {
		return
	}
	if err := s.renameTree(name, tree, body.From, body.To); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "tree": tree, "from": body.From, "to": body.To})
}

func (s *Server) handleFSCopy(w http.ResponseWriter, r *http.Request) {
	s.handleFSBatchTransfer(w, r, false)
}

func (s *Server) handleFSMove(w http.ResponseWriter, r *http.Request) {
	s.handleFSBatchTransfer(w, r, true)
}

func (s *Server) handleFSBatchTransfer(w http.ResponseWriter, r *http.Request, move bool) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if name == "" {
		s.writeErr(w, 400, "site name required")
		return
	}
	if !s.requireSiteScope(w, r, name, "files") {
		return
	}
	if _, ok := s.requireSiteName(w, r); !ok {
		return
	}
	var body struct {
		Tree  string   `json:"tree"`
		Paths []string `json:"paths"`
		Dest  string   `json:"dest"`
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
	if !requireFSWriteTree(w, s, tree) {
		return
	}
	if len(body.Paths) == 0 {
		s.writeErr(w, 400, "paths is required")
		return
	}
	destDir := strings.TrimSpace(body.Dest)
	done := make([]string, 0, len(body.Paths))
	for _, p := range body.Paths {
		from := strings.TrimSpace(p)
		if from == "" {
			s.writeErr(w, 400, "empty path")
			return
		}
		base := filepath.Base(from)
		to := base
		if destDir != "" && destDir != "." {
			to = filepath.ToSlash(filepath.Join(destDir, base))
		}
		var err error
		if move {
			err = s.renameTree(name, tree, from, to)
		} else {
			err = s.copyTree(name, tree, from, to)
		}
		if err != nil {
			s.writeErr(w, 400, fmt.Sprintf("%s: %s", from, err.Error()))
			return
		}
		done = append(done, to)
	}
	op := "copied"
	if move {
		op = "moved"
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "tree": tree, "op": op, "dest": destDir, "paths": done})
}

func (s *Server) handleFSRaw(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if name == "" {
		s.writeErr(w, 400, "site name required")
		return
	}
	if !s.requireSiteScope(w, r, name, "files") {
		return
	}
	if _, ok := s.requireSiteName(w, r); !ok {
		return
	}
	tree, err := parseFSTree(r.URL.Query().Get("tree"))
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	path := r.URL.Query().Get("path")
	fname, data, err := s.readTreeFile(name, tree, path)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	ct := contentTypeForName(fname)
	inline := r.URL.Query().Get("inline") == "1" || strings.HasPrefix(ct, "image/")
	w.Header().Set("Content-Type", ct)
	if inline {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename=%q`, fname))
	} else {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, fname))
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(200)
	_, _ = w.Write(data)
}

func contentTypeForName(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".png"):
		return "image/png"
	case strings.HasSuffix(lower, ".jpg"), strings.HasSuffix(lower, ".jpeg"):
		return "image/jpeg"
	case strings.HasSuffix(lower, ".gif"):
		return "image/gif"
	case strings.HasSuffix(lower, ".webp"):
		return "image/webp"
	case strings.HasSuffix(lower, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(lower, ".ico"):
		return "image/x-icon"
	case strings.HasSuffix(lower, ".avif"):
		return "image/avif"
	default:
		return "application/octet-stream"
	}
}

func (s *Server) handleFSContentGet(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if name == "" {
		s.writeErr(w, 400, "site name required")
		return
	}
	if !s.requireSiteScope(w, r, name, "files") {
		return
	}
	if _, ok := s.requireSiteName(w, r); !ok {
		return
	}
	tree, err := parseFSTree(r.URL.Query().Get("tree"))
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		s.writeErr(w, 400, "path is required")
		return
	}
	fname, data, err := s.readTreeFile(name, tree, path)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if len(data) > maxPublicEditBytes {
		s.writeErr(w, 400, fmt.Sprintf("file exceeds editor limit of %d bytes — download instead", maxPublicEditBytes))
		return
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		s.writeErr(w, 400, "binary file — download instead of editing")
		return
	}
	s.writeJSON(w, 200, map[string]any{
		"ok":      true,
		"tree":    tree,
		"path":    path,
		"name":    fname,
		"content": string(data),
		"size":    len(data),
	})
}

func (s *Server) handleFSContentPut(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if name == "" {
		s.writeErr(w, 400, "site name required")
		return
	}
	if !s.requireSiteScope(w, r, name, "files") {
		return
	}
	if _, ok := s.requireSiteName(w, r); !ok {
		return
	}
	var body struct {
		Tree    string `json:"tree"`
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxPublicEditBytes+4096)).Decode(&body); err != nil {
		s.writeErr(w, 400, "invalid JSON body")
		return
	}
	tree, err := parseFSTree(body.Tree)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if !requireFSWriteTree(w, s, tree) {
		return
	}
	path := strings.TrimSpace(body.Path)
	if path == "" {
		s.writeErr(w, 400, "path is required")
		return
	}
	data := []byte(body.Content)
	if len(data) > maxPublicEditBytes {
		s.writeErr(w, 400, fmt.Sprintf("content exceeds editor limit of %d bytes", maxPublicEditBytes))
		return
	}
	if err := s.writeTreeFile(name, tree, path, data); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "tree": tree, "path": path, "size": len(data)})
}

func (s *Server) handleFSUpload(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if name == "" {
		s.writeErr(w, 400, "site name required")
		return
	}
	if !s.requireSiteScope(w, r, name, "files") {
		return
	}
	if _, ok := s.requireSiteName(w, r); !ok {
		return
	}
	if err := r.ParseMultipartForm(maxPublicFileBytes + 1024); err != nil {
		s.writeErr(w, 400, "invalid multipart form")
		return
	}
	tree, err := parseFSTree(r.FormValue("tree"))
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if !requireFSWriteTree(w, s, tree) {
		return
	}
	dir := strings.TrimSpace(r.FormValue("path"))
	file, hdr, err := r.FormFile("file")
	if err != nil {
		s.writeErr(w, 400, "file is required")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxPublicFileBytes+1))
	if err != nil {
		s.writeErr(w, 400, "read upload")
		return
	}
	if len(data) > maxPublicFileBytes {
		s.writeErr(w, 400, fmt.Sprintf("file exceeds %d bytes", maxPublicFileBytes))
		return
	}
	base := filepath.Base(hdr.Filename)
	rel := base
	if dir != "" && dir != "." {
		rel = filepath.ToSlash(filepath.Join(dir, base))
	}
	if err := s.writeTreeFile(name, tree, rel, data); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "tree": tree, "path": rel, "size": len(data)})
}

func (s *Server) handleFSExtract(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if name == "" {
		s.writeErr(w, 400, "site name required")
		return
	}
	if !s.requireSiteScope(w, r, name, "files") {
		return
	}
	if _, ok := s.requireSiteName(w, r); !ok {
		return
	}
	ct := r.Header.Get("Content-Type")
	var dest, format, archivePath, treeRaw string
	if strings.HasPrefix(ct, "multipart/") {
		sitesMu.Lock()
		_, uploadSite, siteErr := s.findSite(name)
		sitesMu.Unlock()
		if siteErr != nil {
			s.writeErr(w, 500, siteErr.Error())
			return
		}
		maxBytes, limitLabel := siteUploadMax(uploadSite)
		if err := r.ParseMultipartForm(uploadMultipartMemory); err != nil {
			s.writeErr(w, 400, "invalid multipart form")
			return
		}
		treeRaw = r.FormValue("tree")
		dest = strings.TrimSpace(r.FormValue("dest"))
		format = strings.TrimSpace(r.FormValue("format"))
		file, hdr, err := r.FormFile("file")
		if err != nil {
			s.writeErr(w, 400, "file is required")
			return
		}
		defer file.Close()
		if format == "" {
			format = deploy.DetectArchiveFormat(hdr.Filename)
		}
		dir := filepath.Join(s.uploadsRoot(), name)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			s.writeErr(w, 500, "upload dir: "+err.Error())
			return
		}
		safeName := filepath.Base(hdr.Filename)
		if safeName == "" || safeName == "." {
			safeName = "upload.bin"
		}
		staged := filepath.Join(dir, "extract-"+safeName)
		tmp := staged + ".tmp"
		out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
		if err != nil {
			s.writeErr(w, 500, err.Error())
			return
		}
		n, err := io.Copy(out, uploadLimitReader(file, maxBytes))
		closeErr := out.Close()
		if err != nil {
			_ = os.Remove(tmp)
			s.writeErr(w, 400, "read upload")
			return
		}
		if closeErr != nil {
			_ = os.Remove(tmp)
			s.writeErr(w, 500, closeErr.Error())
			return
		}
		if uploadTooBig(n, maxBytes) {
			_ = os.Remove(tmp)
			s.writeErr(w, 400, uploadLimitMessage(limitLabel))
			return
		}
		if err := os.Rename(tmp, staged); err != nil {
			_ = os.Remove(tmp)
			s.writeErr(w, 500, err.Error())
			return
		}
		archivePath = staged
		defer func() { _ = os.Remove(staged) }()
	} else {
		var body struct {
			Tree        string `json:"tree"`
			Dest        string `json:"dest"`
			Format      string `json:"format"`
			Path        string `json:"path"`
			ArchivePath string `json:"archive_path"`
			StagedName  string `json:"staged_name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		treeRaw = body.Tree
		dest = body.Dest
		format = body.Format
		relPath := strings.TrimSpace(body.Path)
		tree, err := parseFSTree(treeRaw)
		if err != nil {
			s.writeErr(w, 400, err.Error())
			return
		}
		if !requireFSWriteTree(w, s, tree) {
			return
		}
		if relPath != "" {
			outDir, err := s.extractTreeArchiveRel(name, tree, relPath, dest, format, s.persistForTree(name, tree))
			if err != nil {
				s.writeErr(w, 400, err.Error())
				return
			}
			s.writeJSON(w, 200, map[string]any{"ok": true, "tree": tree, "dest": dest, "extracted_to": outDir, "path": relPath})
			return
		}
		archivePath = strings.TrimSpace(body.ArchivePath)
		if archivePath == "" && body.StagedName != "" {
			archivePath = filepath.Join(s.uploadsRoot(), name, filepath.Base(body.StagedName))
		}
		if archivePath == "" {
			s.writeErr(w, 400, "file, path, or archive_path is required")
			return
		}
		outDir, err := s.extractTreeArchive(name, tree, archivePath, dest, format, s.persistForTree(name, tree))
		if err != nil {
			s.writeErr(w, 400, err.Error())
			return
		}
		s.writeJSON(w, 200, map[string]any{"ok": true, "tree": tree, "dest": dest, "extracted_to": outDir})
		return
	}
	tree, err := parseFSTree(treeRaw)
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	if !requireFSWriteTree(w, s, tree) {
		return
	}
	outDir, err := s.extractTreeArchive(name, tree, archivePath, dest, format, s.persistForTree(name, tree))
	if err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "tree": tree, "dest": dest, "extracted_to": outDir})
}

func (s *Server) listTreeDir(domain, tree, path string) ([]helper.PublicFSEntry, error) {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.ListPublicDirArgs{Domain: domain, Tree: tree, Path: path})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{ID: "panel", Operation: ipc.OpListPublicDir, Args: raw})
		if err != nil {
			return nil, err
		}
		if !resp.OK {
			return nil, fmt.Errorf("%s", resp.Error)
		}
		var entries []helper.PublicFSEntry
		if err := json.Unmarshal([]byte(resp.Message), &entries); err != nil {
			return nil, err
		}
		return entries, nil
	}
	return s.ops().ListTreeDir(domain, tree, path)
}

func (s *Server) mkdirTree(domain, tree, path string) error {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.MkdirPublicArgs{Domain: domain, Tree: tree, Path: path})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{ID: "panel", Operation: ipc.OpMkdirPublic, Args: raw})
		if err != nil {
			return err
		}
		if !resp.OK {
			return fmt.Errorf("%s", resp.Error)
		}
		return nil
	}
	return s.ops().MkdirTree(domain, tree, path)
}

func (s *Server) renameTree(domain, tree, from, to string) error {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.RenamePublicArgs{Domain: domain, Tree: tree, From: from, To: to})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{ID: "panel", Operation: ipc.OpRenamePublic, Args: raw})
		if err != nil {
			return err
		}
		if !resp.OK {
			return fmt.Errorf("%s", resp.Error)
		}
		return nil
	}
	return s.ops().RenameTree(domain, tree, from, to)
}

func (s *Server) copyTree(domain, tree, from, to string) error {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.CopyPublicArgs{Domain: domain, Tree: tree, From: from, To: to})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{ID: "panel", Operation: ipc.OpCopyPublic, Args: raw})
		if err != nil {
			return err
		}
		if !resp.OK {
			return fmt.Errorf("%s", resp.Error)
		}
		return nil
	}
	return s.ops().CopyTree(domain, tree, from, to)
}

func (s *Server) deleteTreePath(domain, tree, path string, recursive bool) error {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.DeletePublicPathArgs{Domain: domain, Tree: tree, Path: path, Recursive: recursive})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{ID: "panel", Operation: ipc.OpDeletePublicPath, Args: raw})
		if err != nil {
			return err
		}
		if !resp.OK {
			return fmt.Errorf("%s", resp.Error)
		}
		return nil
	}
	return s.ops().DeleteTreePath(domain, tree, path, recursive)
}

func (s *Server) readTreeFile(domain, tree, path string) (string, []byte, error) {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.ReadPublicFileArgs{Domain: domain, Tree: tree, Path: path})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{ID: "panel", Operation: ipc.OpReadPublicFile, Args: raw})
		if err != nil {
			return "", nil, err
		}
		if !resp.OK {
			return "", nil, fmt.Errorf("%s", resp.Error)
		}
		var body struct {
			Name       string `json:"name"`
			ContentB64 string `json:"content_b64"`
		}
		if err := json.Unmarshal([]byte(resp.Message), &body); err != nil {
			return "", nil, err
		}
		data, err := base64.StdEncoding.DecodeString(body.ContentB64)
		if err != nil {
			return "", nil, err
		}
		return body.Name, data, nil
	}
	return s.ops().ReadTreeFile(domain, tree, path)
}

func (s *Server) writeTreeFile(domain, tree, path string, data []byte) error {
	if s.HelperSocket != "" {
		return (&ipc.SiteClient{Socket: s.HelperSocket}).WriteTreeFile(domain, tree, path, data)
	}
	return s.ops().WriteTreeFile(domain, tree, path, data)
}

func (s *Server) writePublicFile(domain, path string, data []byte) error {
	return s.writeTreeFile(domain, sites.TreePublic, path, data)
}

func (s *Server) persistForTree(domain, tree string) []string {
	tree = strings.TrimSpace(tree)
	if tree != "" && tree != sites.TreePublic {
		return nil
	}
	sitesMu.Lock()
	_, site, err := s.findSite(domain)
	sitesMu.Unlock()
	if err != nil || site == nil {
		return nil
	}
	return site.PublicPersist()
}

func (s *Server) extractTreeArchive(domain, tree, archivePath, dest, format string, skip []string) (string, error) {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.ExtractPublicArchiveArgs{
			Domain: domain, Tree: tree, ArchivePath: archivePath, Dest: dest, Format: format, Skip: skip,
		})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{ID: "panel", Operation: ipc.OpExtractPublicArchive, Args: raw})
		if err != nil {
			return "", err
		}
		if !resp.OK {
			return "", fmt.Errorf("%s", resp.Error)
		}
		return resp.Message, nil
	}
	return s.ops().ExtractTreeArchive(domain, tree, archivePath, dest, format, skip)
}

func (s *Server) extractTreeArchiveRel(domain, tree, path, dest, format string, skip []string) (string, error) {
	if s.HelperSocket != "" {
		raw, _ := json.Marshal(ipc.ExtractPublicArchiveArgs{
			Domain: domain, Tree: tree, Path: path, Dest: dest, Format: format, Skip: skip,
		})
		resp, err := ipc.Call(s.HelperSocket, ipc.Request{ID: "panel", Operation: ipc.OpExtractPublicArchive, Args: raw})
		if err != nil {
			return "", err
		}
		if !resp.OK {
			return "", fmt.Errorf("%s", resp.Error)
		}
		return resp.Message, nil
	}
	return s.ops().ExtractTreeArchiveRel(domain, tree, path, dest, format, skip)
}
