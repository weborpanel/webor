package deploy_test

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/weborpanel/webor/internal/deploy"
	"github.com/weborpanel/webor/internal/sites"
)

func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := zip.NewWriter(f)
	for name, body := range files {
		fw, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExtractZipFlat(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "site.zip")
	writeZip(t, zp, map[string]string{"index.html": "hello", "css/a.css": "body{}"})
	dest := filepath.Join(dir, "out")
	if err := deploy.ExtractZip(zp, dest); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dest, "index.html"))
	if err != nil || string(body) != "hello" {
		t.Fatalf("body=%q err=%v", body, err)
	}
}

func TestExtractZipSingleTopDir(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "site.zip")
	writeZip(t, zp, map[string]string{"dist/index.html": "from-dist"})
	dest := filepath.Join(dir, "out")
	if err := deploy.ExtractZip(zp, dest); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dest, "index.html"))
	if err != nil || string(body) != "from-dist" {
		t.Fatalf("body=%q err=%v", body, err)
	}
}

func TestExtractZipRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "evil.zip")
	f, err := os.Create(zp)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	fw, err := w.Create("../outside.html")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("nope"))
	_ = w.Close()
	_ = f.Close()
	if err := deploy.ExtractZip(zp, filepath.Join(dir, "out")); err == nil {
		t.Fatal("expected traversal rejection")
	}
}

func TestStaticZipIntoPublic(t *testing.T) {
	prev := sites.RootDir
	sites.RootDir = t.TempDir()
	t.Cleanup(func() { sites.RootDir = prev })

	domain := "zip.example"
	dir := t.TempDir()
	zp := filepath.Join(dir, "a.zip")
	writeZip(t, zp, map[string]string{"index.html": "v1"})
	pub, err := deploy.StaticZip(domain, zp, deploy.StaticZipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if pub != sites.Public(domain) {
		t.Fatalf("pub=%q", pub)
	}
	body, err := os.ReadFile(filepath.Join(sites.Public(domain), "index.html"))
	if err != nil || string(body) != "v1" {
		t.Fatalf("body=%q err=%v", body, err)
	}
}

func TestExtractZipSkipsPersist(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "app.zip")
	writeZip(t, zp, map[string]string{
		"app/server.js":     "wrapped",
		"app/uploads/b.txt": "wrapped-zip",
	})
	dest := filepath.Join(dir, "out")
	if err := os.MkdirAll(filepath.Join(dest, "uploads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "uploads", "a.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := deploy.ExtractZipOpts(zp, dest, deploy.ExtractOptions{
		FlattenSingleTopDir: true,
		SkipPrefixes:        []string{"uploads"},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "uploads", "a.txt"))
	if err != nil || string(got) != "keep" {
		t.Fatalf("uploads overwritten: %q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "uploads", "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("wrapped uploads extracted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "server.js")); err != nil {
		t.Fatal(err)
	}
}
