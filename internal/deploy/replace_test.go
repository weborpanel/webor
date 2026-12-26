package deploy_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/weborpanel/webor/internal/deploy"
)

func TestReplaceZipRemovesLeftovers(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "app.zip")
	writeZip(t, zp, map[string]string{"server.js": "new"})
	dest := filepath.Join(dir, "web")
	if err := os.MkdirAll(filepath.Join(dest, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "package.json"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "src", "old.js"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := deploy.ReplaceZip(zp, dest, nil); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dest, "server.js"))
	if err != nil || string(body) != "new" {
		t.Fatalf("server.js=%q err=%v", body, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "package.json")); !os.IsNotExist(err) {
		t.Fatalf("leftover package.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "src")); !os.IsNotExist(err) {
		t.Fatalf("leftover src: %v", err)
	}
}

func TestReplaceZipKeepsPersist(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "app.zip")
	writeZip(t, zp, map[string]string{
		"app/server.js":     "wrapped",
		"app/uploads/b.txt": "from-zip",
	})
	dest := filepath.Join(dir, "web")
	if err := os.MkdirAll(filepath.Join(dest, "uploads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "uploads", "a.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "old.js"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := deploy.ReplaceZip(zp, dest, []string{"uploads"}); err != nil {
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
	if _, err := os.Stat(filepath.Join(dest, "old.js")); !os.IsNotExist(err) {
		t.Fatalf("leftover old.js: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "app")); !os.IsNotExist(err) {
		t.Fatalf("wrapper dir left in place: %v", err)
	}
}

func TestReplaceZipFlattensDespiteLeftovers(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "app.zip")
	writeZip(t, zp, map[string]string{"dist/index.js": "from-dist"})
	dest := filepath.Join(dir, "web")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "README.md"), []byte("leftover"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := deploy.ReplaceZip(zp, dest, nil); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dest, "index.js"))
	if err != nil || string(body) != "from-dist" {
		t.Fatalf("flattened index.js=%q err=%v", body, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "dist")); !os.IsNotExist(err) {
		t.Fatalf("wrapper dist remains: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "README.md")); !os.IsNotExist(err) {
		t.Fatalf("leftover README: %v", err)
	}
}

func TestReplaceZipFailedExtractKeepsOldTree(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "bad.zip")
	if err := os.WriteFile(zp, []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "web")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "server.js"), []byte("live"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dest, "uploads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "uploads", "a.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := deploy.ReplaceZip(zp, dest, []string{"uploads"}); err == nil {
		t.Fatal("expected extract failure")
	}
	body, err := os.ReadFile(filepath.Join(dest, "server.js"))
	if err != nil || string(body) != "live" {
		t.Fatalf("live tree changed: %q err=%v", body, err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "uploads", "a.txt"))
	if err != nil || string(got) != "keep" {
		t.Fatalf("persist changed: %q err=%v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if name == "web" || name == "bad.zip" {
			continue
		}
		t.Fatalf("staging leftover %q", name)
	}
}

func TestReplaceZipCreatesMissingPersist(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "app.zip")
	writeZip(t, zp, map[string]string{"server.js": "ok"})
	dest := filepath.Join(dir, "web")
	if err := deploy.ReplaceZip(zp, dest, []string{"uploads"}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dest, "uploads"))
	if err != nil || !st.IsDir() {
		t.Fatalf("uploads dir: %v", err)
	}
}

func TestReplaceZipRecoversPersistFromLeftoverStaging(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "app.zip")
	writeZip(t, zp, map[string]string{"server.js": "new"})
	dest := filepath.Join(dir, "web")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "server.js"), []byte("live"), 0o644); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(dir, ".web.next-crash")
	if err := os.MkdirAll(filepath.Join(staging, "uploads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staging, "uploads", "a.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := deploy.ReplaceZip(zp, dest, []string{"uploads"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "uploads", "a.txt"))
	if err != nil || string(got) != "keep" {
		t.Fatalf("recovered persist: %q err=%v", got, err)
	}
	body, err := os.ReadFile(filepath.Join(dest, "server.js"))
	if err != nil || string(body) != "new" {
		t.Fatalf("server.js=%q err=%v", body, err)
	}
}

func TestReplaceZipKeepsNestedPersist(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "app.zip")
	writeZip(t, zp, map[string]string{"server.js": "new"})
	dest := filepath.Join(dir, "web")
	if err := os.MkdirAll(filepath.Join(dest, "var", "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "var", "data", "db"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "var", "tmp"), []byte("drop"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := deploy.ReplaceZip(zp, dest, []string{"var/data"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "var", "data", "db"))
	if err != nil || string(got) != "keep" {
		t.Fatalf("nested persist: %q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "var", "tmp")); !os.IsNotExist(err) {
		t.Fatalf("sibling of nested persist kept: %v", err)
	}
}
