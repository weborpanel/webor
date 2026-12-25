// Package secretfiles stores per-site secret files and exposes a site-readable copy.
package secretfiles

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/weborpanel/webor/internal/sites"
)

const (
	// MaxBytes is the upload cap for one secret file.
	MaxBytes = 64 * 1024
	// DirName is the site-root directory that holds runtime copies.
	DirName = "secret-files"
)

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// File is list metadata. Contents are never returned after upload.
type File struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
	Path    string    `json:"path"`
}

// ValidName rejects path separators and names that could escape the store.
func ValidName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("file name is required")
	}
	if name != filepath.Base(name) || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("invalid file name")
	}
	if !nameRE.MatchString(name) {
		return fmt.Errorf("file name must use letters, digits, dots, dashes, or underscores")
	}
	return nil
}

// CanonicalDir is {stateDir}/secrets/<domain>.files.
func CanonicalDir(stateDir, domain string) string {
	return filepath.Join(stateDir, "secrets", strings.ToLower(strings.TrimSpace(domain))+".files")
}

// CanonicalPath is the stored copy. The site process cannot read this path.
func CanonicalPath(stateDir, domain, name string) string {
	return filepath.Join(CanonicalDir(stateDir, domain), name)
}

// RuntimeDir is /srv/sites/<domain>/secret-files.
func RuntimeDir(domain string) string {
	return filepath.Join(sites.Root(domain), DirName)
}

// RuntimePath is the path a site process can open.
func RuntimePath(domain, name string) string {
	return filepath.Join(RuntimeDir(domain), name)
}

// ValidateContent checks size and, when the file is a service-account JSON, required fields.
func ValidateContent(name string, data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("file is empty")
	}
	if len(data) > MaxBytes {
		return fmt.Errorf("file is larger than %d bytes", MaxBytes)
	}
	if looksLikeServiceAccount(name, data) {
		return validateServiceAccount(data)
	}
	if strings.HasSuffix(strings.ToLower(name), ".json") {
		var raw any
		if err := json.Unmarshal(data, &raw); err != nil {
			return fmt.Errorf("file is not valid JSON")
		}
	}
	return nil
}

func looksLikeServiceAccount(name string, data []byte) bool {
	lower := strings.ToLower(name)
	if strings.Contains(lower, "firebase") && strings.HasSuffix(lower, ".json") {
		return true
	}
	var probe struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(probe.Type), "service_account")
}

func validateServiceAccount(data []byte) error {
	var sa struct {
		Type        string `json:"type"`
		ProjectID   string `json:"project_id"`
		PrivateKey  string `json:"private_key"`
		ClientEmail string `json:"client_email"`
	}
	if err := json.Unmarshal(data, &sa); err != nil {
		return fmt.Errorf("service account JSON is invalid")
	}
	if !strings.EqualFold(strings.TrimSpace(sa.Type), "service_account") {
		return fmt.Errorf("service account JSON must have type service_account")
	}
	if strings.TrimSpace(sa.ProjectID) == "" || strings.TrimSpace(sa.ClientEmail) == "" {
		return fmt.Errorf("service account JSON needs project_id and client_email")
	}
	block, _ := pem.Decode([]byte(sa.PrivateKey))
	if block == nil || !strings.Contains(block.Type, "PRIVATE KEY") {
		return fmt.Errorf("service account JSON needs a PEM private_key")
	}
	return nil
}

// Put writes the canonical copy. Call Materialize afterward so the site can read it.
func Put(stateDir, domain, name string, data []byte) error {
	if err := ValidName(name); err != nil {
		return err
	}
	if err := ValidateContent(name, data); err != nil {
		return err
	}
	dir := CanonicalDir(stateDir, domain)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	path := CanonicalPath(stateDir, domain, name)
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// Remove deletes the canonical copy. Materialize removes the runtime copy.
func Remove(stateDir, domain, name string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	err := os.Remove(CanonicalPath(stateDir, domain, name))
	if os.IsNotExist(err) {
		return fmt.Errorf("secret file not found")
	}
	return err
}

// List returns canonical files with the runtime path the process should use.
func List(stateDir, domain string) ([]File, error) {
	entries, err := os.ReadDir(CanonicalDir(stateDir, domain))
	if err != nil {
		if os.IsNotExist(err) {
			return []File{}, nil
		}
		return nil, err
	}
	out := make([]File, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if err := ValidName(e.Name()); err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, File{
			Name:    e.Name(),
			Size:    info.Size(),
			ModTime: info.ModTime().UTC(),
			Path:    RuntimePath(domain, e.Name()),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// RemoveSite deletes every canonical file for a site.
func RemoveSite(stateDir, domain string) error {
	return os.RemoveAll(CanonicalDir(stateDir, domain))
}

// Materialize copies canonical files into the site tree and removes stale copies.
// Runtime files are mode 0600 and owned by the site user when that user exists.
func Materialize(stateDir, domain string) error {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return fmt.Errorf("domain is required")
	}
	files, err := List(stateDir, domain)
	if err != nil {
		return err
	}
	runtime := RuntimeDir(domain)
	if len(files) == 0 {
		_ = os.RemoveAll(runtime)
		return nil
	}
	if err := os.MkdirAll(sites.Root(domain), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(runtime, 0o750); err != nil {
		return err
	}
	keep := map[string]struct{}{}
	for _, f := range files {
		data, err := os.ReadFile(CanonicalPath(stateDir, domain, f.Name))
		if err != nil {
			return err
		}
		dst := RuntimePath(domain, f.Name)
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			return err
		}
		_ = os.Chmod(dst, 0o600)
		keep[f.Name] = struct{}{}
	}
	entries, err := os.ReadDir(runtime)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if _, ok := keep[e.Name()]; ok {
			continue
		}
		_ = os.RemoveAll(filepath.Join(runtime, e.Name()))
	}
	chownRuntime(domain, runtime)
	return nil
}

func chownRuntime(domain, runtime string) {
	u, err := user.Lookup(sites.Username(domain))
	if err != nil {
		_ = os.Chmod(runtime, 0o750)
		return
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	_ = os.Chown(runtime, uid, gid)
	_ = os.Chmod(runtime, 0o750)
	entries, err := os.ReadDir(runtime)
	if err != nil {
		return
	}
	for _, e := range entries {
		path := filepath.Join(runtime, e.Name())
		_ = os.Chown(path, uid, gid)
		_ = os.Chmod(path, 0o600)
	}
}
