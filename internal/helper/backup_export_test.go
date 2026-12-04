package helper

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWriteTarGzRoundTrip(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "srv", "sites"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "manifest.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "srv", "sites", "index.html"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	dest := filepath.Join(dir, "out.tar.gz")
	if err := writeTarGz(src, dest); err != nil {
		t.Fatal(err)
	}
	names := tarNames(t, dest)
	if !names["manifest.json"] || !names["srv/sites/index.html"] {
		t.Fatalf("names=%v", names)
	}
}

func TestOpenBackupExportRejectsBadToken(t *testing.T) {
	ops := &Ops{BackupExportRoot: t.TempDir()}
	if _, _, err := ops.OpenBackupExport("../etc/passwd"); err == nil {
		t.Fatal("expected invalid token")
	}
	if _, _, err := ops.OpenBackupExport("abcd"); err == nil {
		t.Fatal("expected invalid token")
	}
}

func TestOpenBackupExportReadsSidecar(t *testing.T) {
	dir := t.TempDir()
	ops := &Ops{BackupExportRoot: dir}
	token := "0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(filepath.Join(dir, token+".tar.gz"), []byte("gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, token+".json"), []byte(`{"filename":"webor-abc-1.tar.gz"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, name, err := ops.OpenBackupExport(token)
	if err != nil {
		t.Fatal(err)
	}
	if name != "webor-abc-1.tar.gz" {
		t.Fatalf("filename=%q", name)
	}
	if filepath.Base(path) != token+".tar.gz" {
		t.Fatalf("path=%s", path)
	}
	ops.RemoveBackupExport(token)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("archive should be removed")
	}
}

func TestSweepStaleExports(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old.tar.gz")
	if err := os.WriteFile(old, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-7 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(dir, "fresh.tar.gz")
	if err := os.WriteFile(fresh, []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}
	sweepStaleExports(dir)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old export should be removed")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal(err)
	}
}

func tarNames(t *testing.T, path string) map[string]bool {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	names := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names[hdr.Name] = true
	}
	return names
}
