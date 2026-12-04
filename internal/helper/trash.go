package helper

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/weborpanel/webor/internal/sites"
)

const (
	// TrashDirName lives directly under the site root, outside every allowlisted tree.
	TrashDirName = ".trash"
	// TrashRetention is how long trashed items are kept before auto-purge.
	TrashRetention = 30 * 24 * time.Hour
	// DefaultTrashMaxBytes is the per-site trash cap.
	DefaultTrashMaxBytes int64 = 1 << 30
	// MaxTrashBatch bounds paths per TrashTreePaths call.
	MaxTrashBatch = 1000

	trashPayload = "payload"
	trashMeta    = "meta.json"

	// DefaultUploadsRoot is where staged zips and uploads live.
	DefaultUploadsRoot = "/var/lib/webor/uploads"
	// zipStagingMaxAge is how long an un-downloaded zip survives.
	zipStagingMaxAge = time.Hour
)

var trashIDRE = regexp.MustCompile(`^[a-f0-9]{32}$`)

// ErrTrashFull is returned when an item does not fit in the per-site trash cap.
var ErrTrashFull = fmt.Errorf("trash is full: delete permanently or empty the trash")

var trashMu sync.Mutex

// TrashItem is one entry in a site's trash.
type TrashItem struct {
	ID        string `json:"id"`
	Tree      string `json:"tree"`
	OrigPath  string `json:"orig_path"`
	Name      string `json:"name"`
	Type      string `json:"type"` // file | dir
	Size      int64  `json:"size"`
	DeletedAt int64  `json:"deleted_at"`
	ExpiresAt int64  `json:"expires_at"`
}

// TrashResult is the per-item outcome of a batch trash operation.
type TrashResult struct {
	Path  string `json:"path,omitempty"` // input path (trash) or restored path (restore)
	ID    string `json:"id,omitempty"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Tree  string `json:"tree,omitempty"`
}

// ValidTrashID reports whether id is a well-formed trash id.
func ValidTrashID(id string) bool { return trashIDRE.MatchString(id) }

// TrashSupportsTree reports whether deletes in tree go to trash (everything but logs).
func TrashSupportsTree(tree string) bool {
	t, err := sites.NormalizeTree(tree)
	if err != nil {
		return false
	}
	return t != sites.TreeLogs
}

func (o *Ops) trashMax() int64 {
	if o != nil && o.TrashMaxBytes > 0 {
		return o.TrashMaxBytes
	}
	return DefaultTrashMaxBytes
}

func (o *Ops) uploadsRoot() string {
	if o != nil && o.UploadsRoot != "" {
		return o.UploadsRoot
	}
	return DefaultUploadsRoot
}

func trashRoot(domain string) string {
	return filepath.Join(sites.Root(domain), TrashDirName)
}

func newTrashID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// treeItemSize returns the byte size of a file or the sum of regular files in a directory.
func treeItemSize(path string) int64 {
	st, err := os.Lstat(path)
	if err != nil {
		return 0
	}
	if !st.IsDir() {
		if st.Mode().IsRegular() {
			return st.Size()
		}
		return 0
	}
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

func readTrashMeta(dir string) (TrashItem, error) {
	var it TrashItem
	raw, err := os.ReadFile(filepath.Join(dir, trashMeta))
	if err != nil {
		return it, err
	}
	if err := json.Unmarshal(raw, &it); err != nil {
		return it, err
	}
	if it.ID != filepath.Base(dir) || !ValidTrashID(it.ID) {
		return it, fmt.Errorf("trash metadata id mismatch")
	}
	return it, nil
}

func writeTrashMeta(dir string, it TrashItem) error {
	raw, err := json.MarshalIndent(it, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, trashMeta+".tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, trashMeta))
}

func trashUsed(domain string) int64 {
	items, _ := listTrashItems(domain)
	var total int64
	for _, it := range items {
		total += it.Size
	}
	return total
}

func listTrashItems(domain string) ([]TrashItem, error) {
	root := trashRoot(domain)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return []TrashItem{}, nil
		}
		return nil, err
	}
	out := make([]TrashItem, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() || !ValidTrashID(e.Name()) {
			continue
		}
		it, err := readTrashMeta(filepath.Join(root, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DeletedAt != out[j].DeletedAt {
			return out[i].DeletedAt > out[j].DeletedAt
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// ListTrash returns a site's trash, newest first.
func (o *Ops) ListTrash(domain string) ([]TrashItem, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	trashMu.Lock()
	defer trashMu.Unlock()
	return listTrashItems(domain)
}

// TrashTreePaths moves paths under an allowlisted tree into the site trash.
// Per-item failures are reported in the results; the returned error is for
// whole-request problems only.
func (o *Ops) TrashTreePaths(domain, tree string, paths []string, recursive bool) ([]TrashResult, error) {
	t, err := sites.NormalizeTree(tree)
	if err != nil {
		return nil, err
	}
	if !TrashSupportsTree(t) {
		return nil, fmt.Errorf("tree %q does not support trash", t)
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("paths is required")
	}
	if len(paths) > MaxTrashBatch {
		return nil, fmt.Errorf("too many paths (max %d)", MaxTrashBatch)
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	root, err := sites.TreeRoot(domain, t)
	if err != nil {
		return nil, err
	}

	trashMu.Lock()
	defer trashMu.Unlock()

	used := trashUsed(domain)
	results := make([]TrashResult, 0, len(paths))
	for _, p := range paths {
		res := TrashResult{Path: p, Tree: t}
		id, size, err := o.trashOne(domain, t, root, p, recursive, used)
		if err != nil {
			res.Error = err.Error()
		} else {
			res.OK = true
			res.ID = id
			used += size
		}
		results = append(results, res)
	}
	return results, nil
}

func (o *Ops) trashOne(domain, tree, treeRoot, rel string, recursive bool, used int64) (string, int64, error) {
	full, err := sites.ResolveTreePath(domain, tree, rel)
	if err != nil {
		return "", 0, err
	}
	if filepath.Clean(full) == filepath.Clean(treeRoot) {
		return "", 0, fmt.Errorf("cannot delete tree root")
	}
	st, err := os.Lstat(full)
	if err != nil {
		return "", 0, err
	}
	typ := "file"
	if st.IsDir() {
		typ = "dir"
		if !recursive {
			ents, err := os.ReadDir(full)
			if err != nil {
				return "", 0, err
			}
			if len(ents) > 0 {
				return "", 0, fmt.Errorf("directory not empty")
			}
		}
	}
	size := treeItemSize(full)
	if used+size > o.trashMax() {
		return "", 0, ErrTrashFull
	}

	id, err := newTrashID()
	if err != nil {
		return "", 0, err
	}
	troot := trashRoot(domain)
	if err := os.MkdirAll(troot, 0o700); err != nil {
		return "", 0, err
	}
	dir := filepath.Join(troot, id)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", 0, err
	}
	payload := filepath.Join(dir, trashPayload)
	if err := os.Rename(full, payload); err != nil {
		_ = os.RemoveAll(dir)
		return "", 0, err
	}
	now := time.Now()
	it := TrashItem{
		ID:        id,
		Tree:      tree,
		OrigPath:  filepath.ToSlash(filepath.Clean(strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/"))),
		Name:      filepath.Base(full),
		Type:      typ,
		Size:      size,
		DeletedAt: now.Unix(),
		ExpiresAt: now.Add(TrashRetention).Unix(),
	}
	if err := writeTrashMeta(dir, it); err != nil {
		// Put it back rather than leaving an unrecoverable payload.
		_ = os.Rename(payload, full)
		_ = os.RemoveAll(dir)
		return "", 0, err
	}
	return id, size, nil
}

// restoreName picks a non-colliding destination: "a.txt" -> "a (restored).txt".
func restoreName(dest string) string {
	dir := filepath.Dir(dest)
	base := filepath.Base(dest)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if ext == base { // dotfile such as ".env"
		stem, ext = base, ""
	}
	for i := 1; i < 1000; i++ {
		suffix := " (restored)"
		if i > 1 {
			suffix = fmt.Sprintf(" (restored %d)", i)
		}
		cand := filepath.Join(dir, stem+suffix+ext)
		if _, err := os.Lstat(cand); os.IsNotExist(err) {
			return cand
		}
	}
	return ""
}

// RestoreTrash moves items back to their original location. Name conflicts
// restore as "name (restored)"; missing parent folders are recreated.
func (o *Ops) RestoreTrash(domain string, ids []string) ([]TrashResult, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if len(ids) == 0 {
		return nil, fmt.Errorf("ids is required")
	}
	if len(ids) > MaxTrashBatch {
		return nil, fmt.Errorf("too many ids (max %d)", MaxTrashBatch)
	}
	trashMu.Lock()
	defer trashMu.Unlock()
	results := make([]TrashResult, 0, len(ids))
	for _, id := range ids {
		res := TrashResult{ID: id}
		restored, tree, err := restoreOne(domain, id)
		if err != nil {
			res.Error = err.Error()
		} else {
			res.OK = true
			res.Path = restored
			res.Tree = tree
		}
		results = append(results, res)
	}
	return results, nil
}

func restoreOne(domain, id string) (string, string, error) {
	if !ValidTrashID(id) {
		return "", "", fmt.Errorf("invalid trash id")
	}
	dir := filepath.Join(trashRoot(domain), id)
	it, err := readTrashMeta(dir)
	if err != nil {
		return "", "", fmt.Errorf("trash item not found")
	}
	if !TrashSupportsTree(it.Tree) {
		return "", "", fmt.Errorf("cannot restore into tree %q", it.Tree)
	}
	dest, err := sites.ResolveTreePath(domain, it.Tree, it.OrigPath)
	if err != nil {
		return "", "", err
	}
	if err := sites.EnsureTreeDir(domain, it.Tree); err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", "", err
	}
	if _, err := os.Lstat(dest); err == nil {
		dest = restoreName(dest)
		if dest == "" {
			return "", "", fmt.Errorf("could not find a free name to restore into")
		}
	} else if !os.IsNotExist(err) {
		return "", "", err
	}
	if err := os.Rename(filepath.Join(dir, trashPayload), dest); err != nil {
		return "", "", err
	}
	_ = os.RemoveAll(dir)
	root, _ := sites.TreeRoot(domain, it.Tree)
	rel, err := filepath.Rel(root, dest)
	if err != nil {
		rel = it.OrigPath
	}
	return filepath.ToSlash(rel), it.Tree, nil
}

// PurgeTrash permanently deletes trash items.
func (o *Ops) PurgeTrash(domain string, ids []string) ([]TrashResult, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if len(ids) == 0 {
		return nil, fmt.Errorf("ids is required")
	}
	if len(ids) > MaxTrashBatch {
		return nil, fmt.Errorf("too many ids (max %d)", MaxTrashBatch)
	}
	trashMu.Lock()
	defer trashMu.Unlock()
	results := make([]TrashResult, 0, len(ids))
	for _, id := range ids {
		res := TrashResult{ID: id}
		if !ValidTrashID(id) {
			res.Error = "invalid trash id"
		} else if _, err := os.Lstat(filepath.Join(trashRoot(domain), id)); err != nil {
			res.Error = "trash item not found"
		} else if err := os.RemoveAll(filepath.Join(trashRoot(domain), id)); err != nil {
			res.Error = err.Error()
		} else {
			res.OK = true
		}
		results = append(results, res)
	}
	return results, nil
}

// EmptyTrash permanently deletes everything in a site's trash and returns the count removed.
func (o *Ops) EmptyTrash(domain string) (int, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	trashMu.Lock()
	defer trashMu.Unlock()
	root := trashRoot(domain)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if !ValidTrashID(e.Name()) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ExpireTrash removes trash items past their expiry (and malformed leftovers
// older than a day) for every site, plus stale staged zips. It returns the
// number of items removed.
func (o *Ops) ExpireTrash(now time.Time) (int, error) {
	trashMu.Lock()
	defer trashMu.Unlock()
	removed := 0

	siteDirs, err := os.ReadDir(sites.RootDir)
	if err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	for _, sd := range siteDirs {
		if !sd.IsDir() {
			continue
		}
		root := filepath.Join(sites.RootDir, sd.Name(), TrashDirName)
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !ValidTrashID(e.Name()) {
				continue
			}
			dir := filepath.Join(root, e.Name())
			it, err := readTrashMeta(dir)
			expired := false
			if err != nil {
				if info, ierr := e.Info(); ierr == nil && now.Sub(info.ModTime()) > 24*time.Hour {
					expired = true
				}
			} else if it.ExpiresAt <= now.Unix() {
				expired = true
			}
			if expired {
				if os.RemoveAll(dir) == nil {
					removed++
				}
			}
		}
	}

	removed += sweepZipStaging(o.uploadsRoot(), now)
	return removed, nil
}

// sweepZipStaging deletes zip-*.zip(.tmp) files older than zipStagingMaxAge.
func sweepZipStaging(uploadsRoot string, now time.Time) int {
	dirs, err := os.ReadDir(uploadsRoot)
	if err != nil {
		return 0
	}
	n := 0
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		sub := filepath.Join(uploadsRoot, d.Name())
		files, err := os.ReadDir(sub)
		if err != nil {
			continue
		}
		for _, f := range files {
			name := f.Name()
			if f.IsDir() || !strings.HasPrefix(name, "zip-") ||
				!(strings.HasSuffix(name, ".zip") || strings.HasSuffix(name, ".zip.tmp")) {
				continue
			}
			info, err := f.Info()
			if err != nil || now.Sub(info.ModTime()) <= zipStagingMaxAge {
				continue
			}
			if os.Remove(filepath.Join(sub, name)) == nil {
				n++
			}
		}
	}
	return n
}
