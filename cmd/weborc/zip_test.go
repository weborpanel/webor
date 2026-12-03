package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareStaticExisting(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir("dist", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := prepareStatic("dist"); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareStaticMissingWithoutPackage(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := prepareStatic("dist"); err == nil {
		t.Fatal("expected an error when dist and package.json are missing")
	}
}

func TestZipDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "server.js"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, err := zipDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if len(r.File) != 1 || r.File[0].Name != "server.js" {
		t.Fatalf("entries: %+v", r.File)
	}
}
