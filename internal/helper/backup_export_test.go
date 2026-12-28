package helper

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"filippo.io/age"
)

func TestEncryptedArchiveRoundTrip(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "srv", "sites"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "manifest.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "srv", "sites", "run.sh"), []byte("hi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("run.sh", filepath.Join(src, "srv", "sites", "link")); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(t.TempDir(), "out"+BackupFileExt)
	if err := writeEncryptedArchive(src, dest, "correct horse"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(dest)
	if bytes.Contains(raw, []byte("manifest.json")) {
		t.Fatal("archive is not encrypted")
	}

	if err := extractEncryptedArchive(dest, t.TempDir(), "wrong password"); !errors.Is(err, ErrBackupPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	out := t.TempDir()
	if err := extractEncryptedArchive(dest, out, "correct horse"); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(out, "srv", "sites", "run.sh"))
	if err != nil || st.Mode().Perm()&0o100 == 0 {
		t.Fatalf("run.sh: %v %v", st, err)
	}
	if link, err := os.Readlink(filepath.Join(out, "srv", "sites", "link")); err != nil || link != "run.sh" {
		t.Fatalf("symlink: %q %v", link, err)
	}
}

func TestExtractRejectsEscapes(t *testing.T) {
	for name, entries := range map[string][]tar.Header{
		"dotdot":   {{Name: "../evil", Typeflag: tar.TypeReg, Mode: 0o644}},
		"absolute": {{Name: "/tmp/evil", Typeflag: tar.TypeReg, Mode: 0o644}},
	} {
		t.Run(name, func(t *testing.T) {
			src := writeRawEncrypted(t, entries, "pw-12345678")
			if err := extractEncryptedArchive(src, t.TempDir(), "pw-12345678"); err == nil {
				t.Fatal("expected unsafe path error")
			}
		})
	}

	// A symlink to outside followed by a file "through" it must not write outside.
	outside := t.TempDir()
	src := writeRawEncrypted(t, []tar.Header{
		{Name: "dir", Typeflag: tar.TypeSymlink, Linkname: outside},
		{Name: "dir/pwned", Typeflag: tar.TypeReg, Mode: 0o644},
	}, "pw-12345678")
	_ = extractEncryptedArchive(src, t.TempDir(), "pw-12345678")
	if _, err := os.Stat(filepath.Join(outside, "pwned")); err == nil {
		t.Fatal("file written through symlink")
	}
}

func writeRawEncrypted(t *testing.T, entries []tar.Header, password string) string {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "raw"+BackupFileExt)
	f, err := os.Create(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rcpt, _ := age.NewScryptRecipient(password)
	rcpt.SetWorkFactor(10)
	enc, err := age.Encrypt(f, rcpt)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(enc)
	tw := tar.NewWriter(gz)
	for _, h := range entries {
		hdr := h
		if err := tw.WriteHeader(&hdr); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	return dest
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
	if err := os.WriteFile(filepath.Join(dir, token+".json"), []byte(`{"filename":"webor-abc-1.tar.gz.age"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, name, err := ops.OpenBackupExport(token)
	if err != nil {
		t.Fatal(err)
	}
	if name != "webor-abc-1.tar.gz.age" {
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
