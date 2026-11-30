package helper

import (
	"io"
	"os"
	"path/filepath"

	"github.com/weborpanel/webor/internal/sites"
)

// PublicFSEntry is one listing row under public/.
type PublicFSEntry struct {
	Name  string `json:"name"`
	Type  string `json:"type"` // file | dir
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"` // unix seconds
	Mode  string `json:"mode,omitempty"`
}

const maxPublicReadBytes = 32 * 1024 * 1024

// ListPublicDir lists a directory under the site public root (rel "" = root).
func (o *Ops) ListPublicDir(domain, rel string) ([]PublicFSEntry, error) {
	return o.ListTreeDir(domain, sites.TreePublic, rel)
}

// MkdirPublic creates a directory under public/.
func (o *Ops) MkdirPublic(domain, rel string) error {
	return o.MkdirTree(domain, sites.TreePublic, rel)
}

// RenamePublic renames/moves within public/.
func (o *Ops) RenamePublic(domain, from, to string) error {
	return o.RenameTree(domain, sites.TreePublic, from, to)
}

// DeletePublicPath removes a file or directory under public/.
func (o *Ops) DeletePublicPath(domain, rel string, recursive bool) error {
	return o.DeleteTreePath(domain, sites.TreePublic, rel, recursive)
}

// ReadPublicFile returns file bytes (capped) under public/.
func (o *Ops) ReadPublicFile(domain, rel string) (name string, data []byte, err error) {
	return o.ReadTreeFile(domain, sites.TreePublic, rel)
}

// ReadPublicFileBase64 is ReadPublicFile encoded for IPC Message transport.
func (o *Ops) ReadPublicFileBase64(domain, rel string) (name string, b64 string, size int, err error) {
	return o.ReadTreeFileBase64(domain, sites.TreePublic, rel)
}

// ExtractPublicArchive extracts a staged archive into destRel under public/.
func (o *Ops) ExtractPublicArchive(domain, archivePath, destRel, format string) (string, error) {
	return o.ExtractTreeArchive(domain, sites.TreePublic, archivePath, destRel, format, nil)
}

// ExtractPublicArchiveRel extracts an archive that already lives under public/.
func (o *Ops) ExtractPublicArchiveRel(domain, path, destRel, format string) (string, error) {
	return o.ExtractTreeArchiveRel(domain, sites.TreePublic, path, destRel, format, nil)
}

// CopyPublic copies a file or directory within public/. Destination must not exist.
func (o *Ops) CopyPublic(domain, from, to string) error {
	return o.CopyTree(domain, sites.TreePublic, from, to)
}

func copyPublicFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode.Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chmod(dst, mode.Perm())
	return nil
}

func copyPublicDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	_ = os.Chmod(dst, 0o755)
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		from := filepath.Join(src, e.Name())
		to := filepath.Join(dst, e.Name())
		info, err := e.Info()
		if err != nil {
			return err
		}
		if e.IsDir() {
			if err := copyPublicDir(from, to); err != nil {
				return err
			}
			continue
		}
		if err := copyPublicFile(from, to, info.Mode()); err != nil {
			return err
		}
	}
	return nil
}

// WritePublicFileUnder writes data to a relative path that may include directories.
func (o *Ops) WritePublicFileUnder(domain, dirRel, fileName string, r io.Reader, maxBytes int64) (string, error) {
	return o.WriteTreeFileUnder(domain, sites.TreePublic, dirRel, fileName, r, maxBytes)
}
