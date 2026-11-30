package helper

import (
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/weborpanel/webor/internal/deploy"
	"github.com/weborpanel/webor/internal/sites"
)

func denyLogsWrite(tree string) error {
	t, err := sites.NormalizeTree(tree)
	if err != nil {
		return err
	}
	if !sites.TreeAllowsWrite(t) {
		return fmt.Errorf("tree %q is read-only (delete allowed)", t)
	}
	return nil
}

// ListTreeDir lists a directory under an allowlisted site tree (rel "" = tree root).
func (o *Ops) ListTreeDir(domain, tree, rel string) ([]PublicFSEntry, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if err := sites.EnsureTreeDir(domain, tree); err != nil {
		return nil, err
	}
	dir, err := sites.ResolveTreeRel(domain, tree, rel)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("not a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]PublicFSEntry, 0, len(entries))
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		typ := "file"
		if e.IsDir() {
			typ = "dir"
		}
		out = append(out, PublicFSEntry{
			Name:  e.Name(),
			Type:  typ,
			Size:  info.Size(),
			Mtime: info.ModTime().Unix(),
			Mode:  info.Mode().Perm().String(),
		})
	}
	return out, nil
}

// MkdirTree creates a directory under an allowlisted tree.
func (o *Ops) MkdirTree(domain, tree, rel string) error {
	if err := denyLogsWrite(tree); err != nil {
		return err
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	full, err := sites.ResolveTreePath(domain, tree, rel)
	if err != nil {
		return err
	}
	if err := sites.EnsureTreeDir(domain, tree); err != nil {
		return err
	}
	if err := os.MkdirAll(full, 0o755); err != nil {
		return err
	}
	return os.Chmod(full, 0o755)
}

// RenameTree renames/moves within one allowlisted tree.
func (o *Ops) RenameTree(domain, tree, from, to string) error {
	if err := denyLogsWrite(tree); err != nil {
		return err
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	src, err := sites.ResolveTreePath(domain, tree, from)
	if err != nil {
		return fmt.Errorf("from: %w", err)
	}
	dst, err := sites.ResolveTreePath(domain, tree, to)
	if err != nil {
		return fmt.Errorf("to: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

// DeleteTreePath removes a file or directory under an allowlisted tree.
func (o *Ops) DeleteTreePath(domain, tree, rel string, recursive bool) error {
	domain = strings.ToLower(strings.TrimSpace(domain))
	full, err := sites.ResolveTreePath(domain, tree, rel)
	if err != nil {
		return err
	}
	root, err := sites.TreeRoot(domain, tree)
	if err != nil {
		return err
	}
	if filepath.Clean(full) == filepath.Clean(root) {
		return fmt.Errorf("cannot delete tree root")
	}
	st, err := os.Lstat(full)
	if err != nil {
		return err
	}
	if st.IsDir() {
		if recursive {
			return os.RemoveAll(full)
		}
		return os.Remove(full)
	}
	return os.Remove(full)
}

// ReadTreeFile returns file bytes (capped) under an allowlisted tree.
func (o *Ops) ReadTreeFile(domain, tree, rel string) (name string, data []byte, err error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	full, err := sites.ResolveTreePath(domain, tree, rel)
	if err != nil {
		return "", nil, err
	}
	st, err := os.Stat(full)
	if err != nil {
		return "", nil, err
	}
	if st.IsDir() {
		return "", nil, fmt.Errorf("is a directory")
	}
	if st.Size() > maxPublicReadBytes {
		return "", nil, fmt.Errorf("file exceeds %d bytes", maxPublicReadBytes)
	}
	data, err = os.ReadFile(full)
	if err != nil {
		return "", nil, err
	}
	return filepath.Base(full), data, nil
}

// ReadTreeFileBase64 is ReadTreeFile encoded for IPC Message transport.
func (o *Ops) ReadTreeFileBase64(domain, tree, rel string) (name string, b64 string, size int, err error) {
	name, data, err := o.ReadTreeFile(domain, tree, rel)
	if err != nil {
		return "", "", 0, err
	}
	return name, base64.StdEncoding.EncodeToString(data), len(data), nil
}

// WriteTreeFile writes data under an allowlisted writable tree.
func (o *Ops) WriteTreeFile(domain, tree, relPath string, data []byte) error {
	if err := denyLogsWrite(tree); err != nil {
		return err
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	full, err := sites.ResolveTreePath(domain, tree, relPath)
	if err != nil {
		return err
	}
	if err := sites.EnsureTreeDir(domain, tree); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	tmp := full + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chmod(full, 0o644)
	return nil
}

// CopyTree copies within one allowlisted tree. Destination must not exist.
func (o *Ops) CopyTree(domain, tree, from, to string) error {
	if err := denyLogsWrite(tree); err != nil {
		return err
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	src, err := sites.ResolveTreePath(domain, tree, from)
	if err != nil {
		return fmt.Errorf("from: %w", err)
	}
	dst, err := sites.ResolveTreePath(domain, tree, to)
	if err != nil {
		return fmt.Errorf("to: %w", err)
	}
	if src == dst {
		return fmt.Errorf("source and destination are the same")
	}
	srcClean := filepath.Clean(src)
	dstClean := filepath.Clean(dst)
	if strings.HasPrefix(dstClean, srcClean+string(filepath.Separator)) {
		return fmt.Errorf("cannot copy a directory into itself")
	}
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("destination already exists")
	} else if !os.IsNotExist(err) {
		return err
	}
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if err := sites.EnsureTreeDir(domain, tree); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if st.IsDir() {
		return copyPublicDir(src, dst)
	}
	return copyPublicFile(src, dst, st.Mode())
}

// ExtractTreeArchive extracts a staged archive into destRel under an allowlisted tree.
func (o *Ops) ExtractTreeArchive(domain, tree, archivePath, destRel, format string, skip []string) (string, error) {
	if err := denyLogsWrite(tree); err != nil {
		return "", err
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	if err := validateTreeArchivePath(domain, tree, archivePath); err != nil {
		return "", err
	}
	if format == "" {
		format = deploy.DetectArchiveFormat(archivePath)
	}
	if format == "" {
		return "", fmt.Errorf("could not detect archive format")
	}
	if err := sites.EnsureTreeDir(domain, tree); err != nil {
		return "", err
	}
	dest, err := sites.ResolveTreeRel(domain, tree, destRel)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return "", err
	}
	st, err := os.Stat(dest)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("extract destination is not a directory")
	}
	treeRoot, err := sites.TreeRoot(domain, tree)
	if err != nil {
		return "", err
	}
	flatten := filepath.Clean(dest) == filepath.Clean(treeRoot)
	if err := deploy.ExtractArchive(archivePath, dest, format, deploy.ExtractOptions{
		FlattenSingleTopDir: flatten,
		SkipPrefixes:        skip,
	}); err != nil {
		return "", err
	}
	return dest, nil
}

// ExtractTreeArchiveRel extracts an archive that already lives under the tree.
func (o *Ops) ExtractTreeArchiveRel(domain, tree, path, destRel, format string, skip []string) (string, error) {
	if err := denyLogsWrite(tree); err != nil {
		return "", err
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	abs, err := sites.ResolveTreePath(domain, tree, path)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if st.IsDir() {
		return "", fmt.Errorf("path is a directory")
	}
	return o.ExtractTreeArchive(domain, tree, abs, destRel, format, skip)
}

func validateTreeArchivePath(domain, tree, archivePath string) error {
	clean := filepath.Clean(archivePath)
	if !filepath.IsAbs(clean) {
		return fmt.Errorf("archive_path must be absolute")
	}
	treeRoot, err := sites.TreeRoot(domain, tree)
	if err != nil {
		return err
	}
	allowed := []string{
		sites.Tmp(domain) + string(filepath.Separator),
		filepath.Join("/var/lib/webor/uploads", domain) + string(filepath.Separator),
		filepath.Clean(treeRoot) + string(filepath.Separator),
	}
	ok := false
	for _, prefix := range allowed {
		if strings.HasPrefix(clean, prefix) {
			ok = true
			break
		}
	}
	if !ok {
		return fmt.Errorf("archive_path %q not under allowed directories", clean)
	}
	format := deploy.DetectArchiveFormat(clean)
	if format == "" {
		return fmt.Errorf("archive_path must be .zip, .tar, .tar.gz or .tgz")
	}
	return nil
}

// WriteTreeFileUnder writes data to a relative path that may include directories.
func (o *Ops) WriteTreeFileUnder(domain, tree, dirRel, fileName string, r io.Reader, maxBytes int64) (string, error) {
	fileName = filepath.Base(strings.TrimSpace(fileName))
	if fileName == "" || fileName == "." || fileName == ".." {
		return "", fmt.Errorf("file name is required")
	}
	rel := fileName
	if strings.TrimSpace(dirRel) != "" && dirRel != "." {
		rel = filepath.ToSlash(filepath.Join(dirRel, fileName))
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > maxBytes {
		return "", fmt.Errorf("file exceeds %d bytes", maxBytes)
	}
	if err := o.WriteTreeFile(domain, tree, rel, data); err != nil {
		return "", err
	}
	return rel, nil
}
