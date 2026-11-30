package deploy

import (
	"os"
	"path/filepath"
	"strings"
)

// soleTopDir returns the only top-level directory name when every entry lives under it.
func soleTopDir(names []string) string {
	top := ""
	sawChild := false
	for _, raw := range names {
		name := slashClean(raw)
		if name == "" || name == "." {
			continue
		}
		root, rest, has := strings.Cut(name, "/")
		if root == "" || root == "." || root == ".." {
			return ""
		}
		if top == "" {
			top = root
		} else if root != top {
			return ""
		}
		if !has {
			continue
		}
		if rest != "" {
			sawChild = true
		}
	}
	if !sawChild {
		return ""
	}
	return top
}

// entrySkipped reports whether name, after an optional single wrapper directory, is under a persist path.
func entrySkipped(name string, prefixes []string, top string) bool {
	name = slashClean(name)
	if name == "" || name == "." {
		return false
	}
	if top != "" {
		if name == top {
			return false
		}
		prefix := top + "/"
		if strings.HasPrefix(name, prefix) {
			name = strings.TrimPrefix(name, prefix)
		}
	}
	for _, p := range prefixes {
		p = slashClean(p)
		if p == "" || p == "." {
			continue
		}
		if name == p || strings.HasPrefix(name, p+"/") {
			return true
		}
	}
	return false
}

func ensurePersistDirs(dest string, prefixes []string) error {
	for _, p := range prefixes {
		p = slashClean(p)
		if p == "" || p == "." || strings.Contains(p, "..") {
			continue
		}
		if err := os.MkdirAll(filepath.Join(dest, filepath.FromSlash(p)), 0o755); err != nil {
			return err
		}
	}
	return nil
}

func slashClean(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, `\`, "/"))
	p = strings.Trim(p, "/")
	if p == "" {
		return ""
	}
	return filepath.ToSlash(filepath.Clean(p))
}
