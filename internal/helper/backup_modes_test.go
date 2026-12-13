package helper

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/sites"
)

func writeMode(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func TestNormalizeRestoredModesMakesServedTreesReadable(t *testing.T) {
	sites.RootDir = t.TempDir()
	t.Cleanup(func() { sites.RootDir = "/srv/sites" })

	domain := "ex.com"
	root := sites.Root(domain)

	// Legacy snapshot: every file 0600, directories 0700.
	writeMode(t, filepath.Join(root, "public", "index.html"), []byte("<html>"), 0o600)
	writeMode(t, filepath.Join(root, "public", "assets", "index-abc.js"), []byte("console.log(1)"), 0o600)
	writeMode(t, filepath.Join(root, "dist", "app.js"), []byte("x"), 0o600)
	writeMode(t, filepath.Join(root, "errors", "404.html"), []byte("nf"), 0o600)
	for _, d := range []string{
		filepath.Join(root, "public"),
		filepath.Join(root, "public", "assets"),
		filepath.Join(root, "dist"),
		filepath.Join(root, "errors"),
	} {
		if err := os.Chmod(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// Private data and a binary outside served dirs.
	writeMode(t, filepath.Join(root, "data", "app.sqlite"), []byte("SQLite format 3\x00"), 0o600)
	writeMode(t, filepath.Join(root, "apis", "api", "server"), []byte("\x7fELFrest"), 0o600)
	writeMode(t, filepath.Join(root, "run.sh"), []byte("#!/bin/sh\necho hi\n"), 0o600)
	writeMode(t, filepath.Join(root, "apis", "api", "keep-exec"), []byte("\x7fELFrest"), 0o750)

	// A symlink in public must never lead chmod to its target.
	secret := filepath.Join(t.TempDir(), "secret")
	writeMode(t, secret, []byte("do not expose"), 0o600)
	if err := os.Symlink(secret, filepath.Join(root, "public", "link")); err != nil {
		t.Fatal(err)
	}

	site := &config.Site{
		Name: domain,
		Type: config.SiteTypeStatic,
		Routes: []config.SiteRoute{
			{Name: "web", Path: "/", Handler: config.RouteHandlerStatic, Enabled: true, Dir: "dist"},
		},
	}
	if err := normalizeRestoredModes(domain, site); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{
		filepath.Join(root, "public", "index.html"),
		filepath.Join(root, "public", "assets", "index-abc.js"),
		filepath.Join(root, "dist", "app.js"),
		filepath.Join(root, "errors", "404.html"),
	} {
		if got := modeOf(t, p); got&0o044 != 0o044 {
			t.Fatalf("%s mode %o: want group+other read", p, got)
		}
	}
	for _, d := range []string{
		filepath.Join(root, "public"),
		filepath.Join(root, "public", "assets"),
		filepath.Join(root, "dist"),
		filepath.Join(root, "errors"),
	} {
		if got := modeOf(t, d); got&0o055 != 0o055 {
			t.Fatalf("%s mode %o: want group+other search/read", d, got)
		}
	}

	if got := modeOf(t, filepath.Join(root, "data", "app.sqlite")); got != 0o600 {
		t.Fatalf("private data mode %o, want 600", got)
	}
	if got := modeOf(t, filepath.Join(root, "apis", "api", "server")); got&0o100 == 0 {
		t.Fatalf("ELF binary mode %o, want owner exec", got)
	}
	if got := modeOf(t, filepath.Join(root, "run.sh")); got&0o100 == 0 {
		t.Fatalf("script mode %o, want owner exec", got)
	}
	if got := modeOf(t, filepath.Join(root, "apis", "api", "keep-exec")); got != 0o750 {
		t.Fatalf("already-executable mode %o, want 750 unchanged", got)
	}
	if got := modeOf(t, secret); got != 0o600 {
		t.Fatalf("symlink target mode %o, want 600 unchanged", got)
	}
}

func TestServedDirsRejectsEscapingRouteDirs(t *testing.T) {
	sites.RootDir = t.TempDir()
	t.Cleanup(func() { sites.RootDir = "/srv/sites" })

	site := &config.Site{
		Name: "ex.com",
		Type: config.SiteTypeStatic,
		Routes: []config.SiteRoute{
			{Name: "a", Path: "/", Handler: config.RouteHandlerStatic, Enabled: true, Dir: "../other"},
			{Name: "b", Path: "/b", Handler: config.RouteHandlerStatic, Enabled: true, Dir: "/etc"},
			{Name: "c", Path: "/c", Handler: config.RouteHandlerStatic, Enabled: true, Dir: "."},
			{Name: "d", Path: "/d", Handler: config.RouteHandlerStatic, Enabled: true, Dir: "dist"},
		},
	}
	got := servedDirs("ex.com", site)
	root := sites.Root("ex.com")
	want := map[string]bool{
		sites.Public("ex.com"):      true,
		sites.Errors("ex.com"):      true,
		filepath.Join(root, "dist"): true,
	}
	if len(got) != len(want) {
		t.Fatalf("dirs=%v", got)
	}
	for _, d := range got {
		if !want[d] {
			t.Fatalf("unexpected served dir %q in %v", d, got)
		}
	}
}

func TestCopyFilePreservesMode(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "sub", "dst")
	writeMode(t, src, []byte("data"), 0o644)
	if err := copyFile(src, dst); err != nil {
		t.Fatal(err)
	}
	if got := modeOf(t, dst); got != 0o644 {
		t.Fatalf("mode %o, want 644", got)
	}
	writeMode(t, src, []byte("exe"), 0o755)
	if err := copyFile(src, dst); err != nil {
		t.Fatal(err)
	}
	if got := modeOf(t, dst); got != 0o755 {
		t.Fatalf("mode %o, want 755", got)
	}
}
