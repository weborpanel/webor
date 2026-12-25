package secretfiles

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weborpanel/webor/internal/sites"
)

func TestValidNameRejectsTraversal(t *testing.T) {
	for _, name := range []string{"", "../x", "a/b", `a\b`, ".hidden", "has space"} {
		if err := ValidName(name); err == nil {
			t.Fatalf("expected reject %q", name)
		}
	}
	if err := ValidName("firebase-adminsdk.json"); err != nil {
		t.Fatal(err)
	}
}

func TestPutListMaterializeRemove(t *testing.T) {
	state := t.TempDir()
	root := t.TempDir()
	prev := sites.RootDir
	sites.RootDir = root
	t.Cleanup(func() { sites.RootDir = prev })

	domain := "example.com"
	data := []byte("plain-secret")
	if err := Put(state, domain, "token.bin", data); err != nil {
		t.Fatal(err)
	}
	files, err := List(state, domain)
	if err != nil || len(files) != 1 || files[0].Name != "token.bin" {
		t.Fatalf("list: %+v %v", files, err)
	}
	if files[0].Path != RuntimePath(domain, "token.bin") {
		t.Fatalf("path: %s", files[0].Path)
	}
	if err := Materialize(state, domain); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(RuntimePath(domain, "token.bin"))
	if err != nil || string(got) != string(data) {
		t.Fatalf("runtime copy: %q %v", got, err)
	}
	st, err := os.Stat(RuntimePath(domain, "token.bin"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", st, err)
	}
	canon, err := os.Stat(CanonicalPath(state, domain, "token.bin"))
	if err != nil || canon.Mode().Perm() != 0o600 {
		t.Fatalf("canonical mode: %v %v", canon, err)
	}
	if err := Remove(state, domain, "token.bin"); err != nil {
		t.Fatal(err)
	}
	if err := Materialize(state, domain); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(RuntimePath(domain, "token.bin")); !os.IsNotExist(err) {
		t.Fatalf("runtime should be gone: %v", err)
	}
}

func TestServiceAccountValidation(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	ok, _ := json.Marshal(map[string]string{
		"type":         "service_account",
		"project_id":   "demo",
		"client_email": "svc@demo.iam.gserviceaccount.com",
		"private_key":  string(pemBytes),
	})
	if err := ValidateContent("firebase-adminsdk.json", ok); err != nil {
		t.Fatal(err)
	}
	bad, _ := json.Marshal(map[string]string{"type": "service_account", "project_id": "demo"})
	if err := ValidateContent("firebase-adminsdk.json", bad); err == nil {
		t.Fatal("expected missing key to fail")
	}
	if err := ValidateContent("notes.json", []byte("{")); err == nil {
		t.Fatal("expected invalid json to fail")
	}
	if err := ValidateContent("blob.bin", []byte("not json")); err != nil {
		t.Fatal(err)
	}
	huge := []byte(strings.Repeat("a", MaxBytes+1))
	if err := ValidateContent("blob.bin", huge); err == nil {
		t.Fatal("expected size cap")
	}
}

func TestMaterializeDropsStaleRuntimeFile(t *testing.T) {
	state := t.TempDir()
	prev := sites.RootDir
	sites.RootDir = t.TempDir()
	t.Cleanup(func() { sites.RootDir = prev })
	if err := Put(state, "example.com", "keep.json", []byte(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := Materialize(state, "example.com"); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(RuntimeDir("example.com"), "old.bin")
	if err := os.WriteFile(stale, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Materialize(state, "example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale file remained: %v", err)
	}
}
