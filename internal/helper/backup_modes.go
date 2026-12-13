package helper

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/sites"
)

// normalizeRestoredModes repairs permissions after a site tree is restored.
//
// Older snapshots stored every file as 0600, which Caddy (a different user
// than the site user) cannot read, so assets fell through to the SPA/error
// page. This makes the directories Caddy serves world-readable and gives
// binaries and scripts their exec bit back. Symlinks are never followed.
func normalizeRestoredModes(domain string, site *config.Site) error {
	root := sites.Root(domain)
	for _, dir := range servedDirs(domain, site) {
		if err := makeTreeReadable(dir); err != nil {
			return err
		}
	}
	return restoreExecBits(root)
}

// servedDirs lists site directories Caddy reads: public/, errors/ and any
// static route dir from the restored config. Route dirs must stay inside the
// site root and cannot be the root itself.
func servedDirs(domain string, site *config.Site) []string {
	root := sites.Root(domain)
	dirs := []string{sites.Public(domain), sites.Errors(domain)}
	if site == nil {
		return dirs
	}
	cp := *site
	cp.Routes = append([]config.SiteRoute(nil), site.Routes...)
	config.NormalizeSiteRoutes(&cp)
	for _, r := range cp.StaticRoutes() {
		rel := filepath.Clean(filepath.FromSlash(strings.TrimSpace(r.Dir)))
		if rel == "." || rel == "" || filepath.IsAbs(rel) ||
			rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			continue
		}
		dirs = append(dirs, filepath.Join(root, rel))
	}
	return dirs
}

// makeTreeReadable adds read (and search for directories) for group and other
// under dir. Missing dirs and symlinked roots are skipped.
func makeTreeReadable(dir string) error {
	st, err := os.Lstat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return nil
	}
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			return os.Chmod(p, info.Mode().Perm()|0o055)
		case info.Mode().IsRegular():
			return os.Chmod(p, info.Mode().Perm()|0o044)
		}
		return nil
	})
}

// restoreExecBits sets the owner exec bit on ELF binaries and #! scripts that
// lost it. Files that already have any exec bit are left alone.
func restoreExecBits(root string) error {
	st, err := os.Lstat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return nil
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 != 0 || info.Size() < 4 {
			return nil
		}
		if !looksExecutable(p) {
			return nil
		}
		return os.Chmod(p, info.Mode().Perm()|0o100)
	})
}

func looksExecutable(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [4]byte
	n, err := io.ReadFull(f, head[:])
	if err != nil && n < 2 {
		return false
	}
	if n >= 4 && head[0] == 0x7f && head[1] == 'E' && head[2] == 'L' && head[3] == 'F' {
		return true
	}
	return head[0] == '#' && head[1] == '!'
}
