package sites_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weborpanel/webor/internal/sites"
)

func TestNormalizeTree(t *testing.T) {
	got, err := sites.NormalizeTree("")
	if err != nil || got != sites.TreePublic {
		t.Fatalf("empty → public: got %q err=%v", got, err)
	}
	for _, bad := range []string{"/", "..", "data", "releases", "bin", "tmp", "apis", "/srv/sites"} {
		if _, err := sites.NormalizeTree(bad); err == nil {
			t.Fatalf("expected reject %q", bad)
		}
	}
	for _, ok := range sites.AllowedTrees {
		got, err := sites.NormalizeTree(ok)
		if err != nil || got != ok {
			t.Fatalf("%q: got %q err=%v", ok, got, err)
		}
	}
}

func TestResolveTreePathConfinement(t *testing.T) {
	prev := sites.RootDir
	t.Cleanup(func() { sites.RootDir = prev })
	sites.RootDir = t.TempDir()
	domain := "tree.example.com"

	for _, tree := range sites.AllowedTrees {
		if err := sites.EnsureTreeDir(domain, tree); err != nil {
			t.Fatal(tree, err)
		}
		root, err := sites.TreeRoot(domain, tree)
		if err != nil {
			t.Fatal(err)
		}
		// Root itself.
		got, err := sites.ResolveTreeRel(domain, tree, "")
		if err != nil || got != filepath.Clean(root) {
			t.Fatalf("rel root: got %q err=%v want %q", got, err, root)
		}
		// Nested ok.
		full, err := sites.ResolveTreePath(domain, tree, "a/b.txt")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(full, filepath.Clean(root)+string(filepath.Separator)) {
			t.Fatalf("not under root: %s", full)
		}
		// Escapes.
		for _, bad := range []string{"../x", "..", "/etc/passwd", `..\x`, "a/../../etc"} {
			if _, err := sites.ResolveTreePath(domain, tree, bad); err == nil {
				t.Fatalf("tree=%s expected reject %q", tree, bad)
			}
		}
	}

	// Must not resolve under site root alone.
	siteRoot := sites.Root(domain)
	full, err := sites.ResolveTreeRel(domain, sites.TreePublic, "")
	if err != nil {
		t.Fatal(err)
	}
	if full == filepath.Clean(siteRoot) {
		t.Fatal("public tree must not be site root")
	}

	errRoot, err := sites.ResolveTreeRel(domain, sites.TreeErrors, "")
	if err != nil {
		t.Fatal(err)
	}
	if errRoot == filepath.Clean(sites.Public(domain)) {
		t.Fatal("errors tree must not be public")
	}
	if !strings.HasPrefix(errRoot, filepath.Clean(siteRoot)+string(filepath.Separator)) {
		t.Fatalf("errors tree not under site root: %s", errRoot)
	}
	if filepath.Base(errRoot) != "errors" {
		t.Fatalf("errors tree base: %s", errRoot)
	}
}

func TestTreeAllowsWrite(t *testing.T) {
	if !sites.TreeAllowsWrite(sites.TreePublic) || !sites.TreeAllowsWrite(sites.TreeCrons) || !sites.TreeAllowsWrite(sites.TreeErrors) {
		t.Fatal("public/crons/errors should allow write")
	}
	if sites.TreeAllowsWrite(sites.TreeLogs) {
		t.Fatal("logs should not allow write")
	}
	if sites.TreeAllowsWrite("data") {
		t.Fatal("unknown tree")
	}
}

func TestEnsureTreeDirCreates(t *testing.T) {
	prev := sites.RootDir
	t.Cleanup(func() { sites.RootDir = prev })
	sites.RootDir = t.TempDir()
	domain := "ensure.example.com"
	if err := sites.EnsureTreeDir(domain, sites.TreeCrons); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(sites.CronsRoot(domain))
	if err != nil || !st.IsDir() {
		t.Fatalf("crons root: %v", err)
	}
}
