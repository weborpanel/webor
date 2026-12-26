package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ReplaceZip extracts zipPath into destDir, replacing the previous tree.
// persist directories already present in destDir are kept and are not overwritten.
// Extraction happens in a sibling staging directory; destDir is swapped only
// after extract succeeds. A failed extract leaves destDir unchanged.
func ReplaceZip(zipPath, destDir string, persist []string) error {
	destDir = filepath.Clean(strings.TrimSpace(destDir))
	if destDir == "" || destDir == "." || destDir == string(filepath.Separator) {
		return fmt.Errorf("deploy root is required")
	}
	zipPath = strings.TrimSpace(zipPath)
	if zipPath == "" {
		return fmt.Errorf("zip path is required")
	}
	st, err := os.Stat(zipPath)
	if err != nil {
		return fmt.Errorf("zip: %w", err)
	}
	if st.IsDir() {
		return fmt.Errorf("zip path is a directory")
	}

	parent := filepath.Dir(destDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	base := filepath.Base(destDir)
	roots := persistRoots(persist)
	if err := recoverInterruptedReplace(parent, destDir, base, roots); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, "."+base+".next-")
	if err != nil {
		return fmt.Errorf("staging dir: %w", err)
	}
	swapped := false
	defer func() {
		if !swapped {
			_ = os.RemoveAll(staging)
		}
	}()

	if err := ExtractZipOpts(zipPath, staging, ExtractOptions{
		FlattenSingleTopDir: true,
		SkipPrefixes:        roots,
	}); err != nil {
		return err
	}

	live, err := os.Lstat(destDir)
	destExists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if destExists && !live.IsDir() {
		return fmt.Errorf("deploy root is not a directory")
	}

	var moved []string
	if destExists {
		moved, err = movePersist(destDir, staging, roots)
		if err != nil {
			_ = restorePersist(staging, destDir, moved)
			return err
		}
	}

	backup := ""
	if destExists {
		backup, err = os.MkdirTemp(parent, "."+base+".prev-")
		if err != nil {
			_ = restorePersist(staging, destDir, moved)
			return fmt.Errorf("backup dir: %w", err)
		}
		// Rename onto an existing directory is not portable; free the name first.
		if err := os.Remove(backup); err != nil {
			_ = restorePersist(staging, destDir, moved)
			return fmt.Errorf("backup dir: %w", err)
		}
		if err := os.Rename(destDir, backup); err != nil {
			_ = restorePersist(staging, destDir, moved)
			return fmt.Errorf("move current deploy tree: %w", err)
		}
	}

	if err := os.Rename(staging, destDir); err != nil {
		if backup != "" {
			_ = os.Rename(backup, destDir)
		}
		_ = restorePersist(staging, destDir, moved)
		return fmt.Errorf("activate new deploy tree: %w", err)
	}
	swapped = true
	_ = os.Chmod(destDir, 0o755)

	if backup != "" {
		if err := os.RemoveAll(backup); err != nil {
			return fmt.Errorf("remove previous deploy tree: %w", err)
		}
	}
	return nil
}

// recoverInterruptedReplace puts persist directories back if a previous replace
// stopped after moving them, and restores destDir if it was renamed aside.
func recoverInterruptedReplace(parent, destDir, base string, roots []string) error {
	prevs, _ := filepath.Glob(filepath.Join(parent, "."+base+".prev-*"))
	nexts, _ := filepath.Glob(filepath.Join(parent, "."+base+".next-*"))

	if _, err := os.Lstat(destDir); os.IsNotExist(err) && len(prevs) == 1 {
		if err := os.Rename(prevs[0], destDir); err != nil {
			return fmt.Errorf("restore previous deploy tree: %w", err)
		}
		prevs = nil
	}

	if st, err := os.Lstat(destDir); err == nil && st.IsDir() {
		for _, staging := range nexts {
			for _, rel := range roots {
				dst, err := persistJoin(destDir, rel)
				if err != nil {
					return err
				}
				if _, err := os.Lstat(dst); err == nil {
					continue
				} else if !os.IsNotExist(err) {
					return err
				}
				src, err := persistJoin(staging, rel)
				if err != nil {
					continue
				}
				if _, err := os.Lstat(src); err != nil {
					continue
				}
				if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
					return err
				}
				if err := os.Rename(src, dst); err != nil {
					return fmt.Errorf("recover persist %s: %w", rel, err)
				}
			}
		}
	}

	for _, leftover := range append(prevs, nexts...) {
		if filepath.Clean(leftover) == filepath.Clean(destDir) {
			continue
		}
		_ = os.RemoveAll(leftover)
	}
	return nil
}

// persistRoots returns unique persist directories, dropping a path that sits under another.
func persistRoots(in []string) []string {
	var cleaned []string
	seen := map[string]struct{}{}
	for _, raw := range in {
		p := slashClean(raw)
		if p == "" || p == "." || strings.Contains(p, "..") {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		cleaned = append(cleaned, p)
	}
	var roots []string
	for _, p := range cleaned {
		nested := false
		for _, q := range cleaned {
			if p != q && strings.HasPrefix(p, q+"/") {
				nested = true
				break
			}
		}
		if !nested {
			roots = append(roots, p)
		}
	}
	return roots
}

func persistJoin(root, rel string) (string, error) {
	root = filepath.Clean(root)
	full := filepath.Clean(filepath.Join(root, filepath.FromSlash(rel)))
	if full == root || !strings.HasPrefix(full, root+string(filepath.Separator)) {
		return "", fmt.Errorf("persist path escapes deploy root: %q", rel)
	}
	return full, nil
}

func movePersist(from, to string, roots []string) ([]string, error) {
	var moved []string
	for _, rel := range roots {
		src, err := persistJoin(from, rel)
		if err != nil {
			return moved, err
		}
		if _, err := os.Lstat(src); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return moved, err
		}
		dst, err := persistJoin(to, rel)
		if err != nil {
			return moved, err
		}
		if err := os.RemoveAll(dst); err != nil {
			return moved, err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return moved, err
		}
		if err := os.Rename(src, dst); err != nil {
			return moved, fmt.Errorf("keep persist %s: %w", rel, err)
		}
		moved = append(moved, rel)
	}
	return moved, nil
}

func restorePersist(from, to string, moved []string) error {
	var first error
	for i := len(moved) - 1; i >= 0; i-- {
		rel := moved[i]
		src, err := persistJoin(from, rel)
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		if _, err := os.Lstat(src); err != nil {
			continue
		}
		dst, err := persistJoin(to, rel)
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil && first == nil {
			first = err
			continue
		}
		if err := os.Rename(src, dst); err != nil && first == nil {
			first = err
		}
	}
	return first
}
