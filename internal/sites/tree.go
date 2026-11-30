package sites

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Allowlisted site trees for the Files manager. Never includes site root,
// data/, releases/, bin/, tmp/, or apis/. errors/ holds optional HTML error pages.
const (
	TreePublic    = "public"
	TreeCrons     = "crons"
	TreeProcesses = "processes"
	TreeLogs      = "logs"
	TreeErrors    = "errors"
)

// AllowedTrees is the closed set of browseable trees.
var AllowedTrees = []string{TreePublic, TreeCrons, TreeProcesses, TreeLogs, TreeErrors}

// NormalizeTree returns a canonical allowlisted tree name.
// Empty input defaults to public (backward compatible). Unknown values error.
func NormalizeTree(tree string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(tree))
	if t == "" {
		return TreePublic, nil
	}
	switch t {
	case TreePublic, TreeCrons, TreeProcesses, TreeLogs, TreeErrors:
		return t, nil
	default:
		return "", fmt.Errorf("tree %q is not allowed", tree)
	}
}

// TreeRoot returns the absolute on-disk root for an allowlisted tree.
func TreeRoot(domain, tree string) (string, error) {
	t, err := NormalizeTree(tree)
	if err != nil {
		return "", err
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	switch t {
	case TreePublic:
		return Public(domain), nil
	case TreeCrons:
		return CronsRoot(domain), nil
	case TreeProcesses:
		return ProcessesRoot(domain), nil
	case TreeLogs:
		return Logs(domain), nil
	case TreeErrors:
		return Errors(domain), nil
	default:
		return "", fmt.Errorf("tree %q is not allowed", tree)
	}
}

// EnsureTreeDir creates the tree root when missing (public uses EnsurePublicDir).
func EnsureTreeDir(domain, tree string) error {
	t, err := NormalizeTree(tree)
	if err != nil {
		return err
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	if t == TreePublic {
		return EnsurePublicDir(domain)
	}
	root, err := TreeRoot(domain, t)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	return os.Chmod(root, 0o755)
}

// TreeAllowsWrite reports whether mutating ops (except delete) are allowed.
// Logs is read+delete only.
func TreeAllowsWrite(tree string) bool {
	t, err := NormalizeTree(tree)
	if err != nil {
		return false
	}
	return t != TreeLogs
}

// ResolveTreePath joins a relative path under the tree root and rejects escapes.
// Empty rel is rejected; use ResolveTreeRel for the tree root itself.
func ResolveTreePath(domain, tree, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	rel = strings.ReplaceAll(rel, "\\", "/")
	if rel == "" || rel == "." {
		return "", fmt.Errorf("path is required")
	}
	return ResolveTreeRel(domain, tree, rel)
}

// ResolveTreeRel is like ResolveTreePath but allows "" / "." for the tree root.
func ResolveTreeRel(domain, tree, rel string) (string, error) {
	root, err := TreeRoot(domain, tree)
	if err != nil {
		return "", err
	}
	rel = strings.TrimSpace(rel)
	rel = strings.ReplaceAll(rel, "\\", "/")
	// Absolute / host paths are never accepted (do not strip leading "/" first).
	if rel != "" && (rel[0] == '/' || filepath.IsAbs(rel) || strings.Contains(rel, ":")) {
		return "", fmt.Errorf("path escapes tree root")
	}
	if rel == "" || rel == "." {
		return filepath.Clean(root), nil
	}
	if strings.Contains(rel, "..") {
		return "", fmt.Errorf("path escapes tree root")
	}
	clean := filepath.Clean(rel)
	if clean == "." || strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
		return "", fmt.Errorf("path escapes tree root")
	}
	full := filepath.Join(root, clean)
	rootClean := filepath.Clean(root)
	fullClean := filepath.Clean(full)
	if fullClean != rootClean && !strings.HasPrefix(fullClean, rootClean+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes tree root")
	}
	return fullClean, nil
}
