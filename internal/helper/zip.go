package helper

import (
	"archive/zip"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/weborpanel/webor/internal/sites"
)

const (
	// MaxZipEntries bounds files+dirs in one bulk download.
	MaxZipEntries = 50_000
	// MaxZipBytes bounds total uncompressed bytes in one bulk download.
	MaxZipBytes int64 = 2 << 30
	// MaxZipNames bounds top-level names in one request.
	MaxZipNames = 1000
)

var zipTokenRE = regexp.MustCompile(`^[a-f0-9]{32}$`)

// ValidZipToken reports whether token is a well-formed staged-zip token.
func ValidZipToken(token string) bool { return zipTokenRE.MatchString(token) }

// ZipStagedName returns the staging file name for a token.
func ZipStagedName(token string) string { return "zip-" + token + ".zip" }

// ZipResult describes a staged zip ready for download.
type ZipResult struct {
	Token    string `json:"token"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
}

var storedExt = map[string]bool{
	".zip": true, ".gz": true, ".tgz": true, ".bz2": true, ".xz": true, ".zst": true,
	".7z": true, ".rar": true, ".png": true, ".jpg": true, ".jpeg": true, ".gif": true,
	".webp": true, ".avif": true, ".mp3": true, ".mp4": true, ".webm": true, ".mov": true,
	".woff": true, ".woff2": true, ".pdf": true,
}

type zipBudget struct {
	entries int
	bytes   int64
}

func (b *zipBudget) addEntry() error {
	b.entries++
	if b.entries > MaxZipEntries {
		return fmt.Errorf("selection too large: more than %d files", MaxZipEntries)
	}
	return nil
}

func (b *zipBudget) addBytes(n int64) error {
	b.bytes += n
	if b.bytes > MaxZipBytes {
		return fmt.Errorf("selection too large: more than %d GiB", MaxZipBytes>>30)
	}
	return nil
}

// ZipTreePaths zips names (direct children of dir) under an allowlisted tree
// into stagingRoot/<domain>/zip-<token>.zip. Symlinks and special files are skipped.
func (o *Ops) ZipTreePaths(domain, tree, dir string, names []string, stagingRoot string) (ZipResult, error) {
	var res ZipResult
	t, err := sites.NormalizeTree(tree)
	if err != nil {
		return res, err
	}
	if len(names) == 0 {
		return res, fmt.Errorf("names is required")
	}
	if len(names) > MaxZipNames {
		return res, fmt.Errorf("too many items (max %d)", MaxZipNames)
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	if stagingRoot == "" {
		stagingRoot = o.uploadsRoot()
	}
	if err := sites.EnsureTreeDir(domain, t); err != nil {
		return res, err
	}
	base, err := sites.ResolveTreeRel(domain, t, dir)
	if err != nil {
		return res, err
	}
	if st, err := os.Stat(base); err != nil {
		return res, err
	} else if !st.IsDir() {
		return res, fmt.Errorf("not a directory")
	}

	stage := filepath.Join(stagingRoot, domain)
	newDir := false
	if _, err := os.Stat(stage); os.IsNotExist(err) {
		newDir = true
	}
	if err := os.MkdirAll(stage, 0o770); err != nil {
		return res, err
	}
	if newDir {
		shareWithPanel(stage, 0o770)
	}

	tokBytes := make([]byte, 16)
	if _, err := rand.Read(tokBytes); err != nil {
		return res, err
	}
	token := hex.EncodeToString(tokBytes)
	final := filepath.Join(stage, ZipStagedName(token))
	tmp := final + ".tmp"

	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o660)
	if err != nil {
		return res, err
	}
	zw := zip.NewWriter(out)
	budget := &zipBudget{}
	fail := func(err error) (ZipResult, error) {
		_ = zw.Close()
		_ = out.Close()
		_ = os.Remove(tmp)
		return res, err
	}

	added := 0
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || n == "." || n == ".." || strings.ContainsAny(n, `/\`) || strings.Contains(n, "\x00") {
			return fail(fmt.Errorf("invalid name %q", n))
		}
		full := filepath.Join(base, n)
		st, err := os.Lstat(full)
		if err != nil {
			return fail(err)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if st.IsDir() {
			err = filepath.WalkDir(full, func(p string, d fs.DirEntry, werr error) error {
				if werr != nil {
					return werr
				}
				rel, rerr := filepath.Rel(base, p)
				if rerr != nil {
					return rerr
				}
				if d.Type()&os.ModeSymlink != 0 {
					return nil
				}
				info, ierr := d.Info()
				if ierr != nil {
					return ierr
				}
				if info.IsDir() {
					if err := budget.addEntry(); err != nil {
						return err
					}
					added++
					return addZipDir(zw, filepath.ToSlash(rel), info)
				}
				if !info.Mode().IsRegular() {
					return nil
				}
				if err := budget.addEntry(); err != nil {
					return err
				}
				added++
				return addZipFile(zw, budget, p, filepath.ToSlash(rel), info)
			})
			if err != nil {
				return fail(err)
			}
			continue
		}
		if !st.Mode().IsRegular() {
			continue
		}
		if err := budget.addEntry(); err != nil {
			return fail(err)
		}
		added++
		if err := addZipFile(zw, budget, full, n, st); err != nil {
			return fail(err)
		}
	}
	if added == 0 {
		return fail(fmt.Errorf("nothing to download"))
	}
	if err := zw.Close(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return res, err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return res, err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return res, err
	}
	shareWithPanel(final, 0o660)
	st, err := os.Stat(final)
	if err != nil {
		return res, err
	}

	name := strings.TrimSpace(names[0])
	if len(names) > 1 {
		name = filepath.Base(base)
		if filepath.Clean(base) == filepath.Clean(mustTreeRoot(domain, t)) {
			name = t
		}
	}
	return ZipResult{Token: token, Filename: name + ".zip", Size: st.Size()}, nil
}

func mustTreeRoot(domain, tree string) string {
	r, _ := sites.TreeRoot(domain, tree)
	return r
}

func addZipDir(zw *zip.Writer, name string, info fs.FileInfo) error {
	h, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	h.Name = name + "/"
	h.Method = zip.Store
	_, err = zw.CreateHeader(h)
	return err
}

func addZipFile(zw *zip.Writer, budget *zipBudget, path, name string, info fs.FileInfo) error {
	if err := budget.addBytes(info.Size()); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	h.Name = name
	if storedExt[strings.ToLower(filepath.Ext(name))] {
		h.Method = zip.Store
	} else {
		h.Method = zip.Deflate
	}
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	// Guard against the file growing while we read it.
	n, err := io.Copy(w, io.LimitReader(f, info.Size()+1))
	if err != nil {
		return err
	}
	if n > info.Size() {
		return budget.addBytes(n - info.Size())
	}
	return nil
}

// shareWithPanel makes a staged path readable by the unprivileged panel (group webor).
// Best effort: dev/test environments without that group are left as-is.
func shareWithPanel(path string, mode os.FileMode) {
	_ = os.Chmod(path, mode)
	g, err := user.LookupGroup("webor")
	if err != nil {
		return
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return
	}
	_ = os.Chown(path, 0, gid)
}
