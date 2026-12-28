package helper

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/weborpanel/webor/internal/backup"
	"github.com/weborpanel/webor/internal/config"
)

const (
	// BackupFileExt names downloaded backups: a tar.gz encrypted with age (scrypt passphrase).
	BackupFileExt = ".tar.gz.age"
	// MinBackupPasswordLen is the shortest accepted backup file password.
	MinBackupPasswordLen = 8

	defaultBackupImportRoot = "/var/lib/webor/backup-imports"
)

// ErrBackupPassword is returned when a backup file cannot be decrypted.
var ErrBackupPassword = errors.New("wrong password, or not a Webor backup file")

var hostLabelRE = regexp.MustCompile(`[^a-z0-9.-]+`)

// ValidateBackupPassword checks the password used to encrypt a backup file.
func ValidateBackupPassword(pw string) error {
	if len(pw) < MinBackupPasswordLen {
		return fmt.Errorf("backup password must be at least %d characters", MinBackupPasswordLen)
	}
	return nil
}

// BackupFileArgs builds an encrypted backup file straight from the live server (no S3).
type BackupFileArgs struct {
	ConfigPath string
	Password   string
	OwnerUID   int
	OwnerGID   int
}

// BackupExportFile stages a full backup (panel, sites, database dumps) and
// publishes it as an encrypted download. It needs no restic repository.
func (o *Ops) BackupExportFile(ctx context.Context, args BackupFileArgs) (*BackupExportResult, error) {
	if err := ValidateBackupPassword(args.Password); err != nil {
		return nil, err
	}
	cfgPath := args.ConfigPath
	if cfgPath == "" {
		cfgPath = defaultConfigPath
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	runID := time.Now().UTC().Format("20060102T150405Z")
	staging := filepath.Join(o.backupStagingRoot(), "file-"+runID)
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(staging)

	host, _ := os.Hostname()
	if _, err := stageFullBackup(ctx, staging, cfgPath, cfg, host); err != nil {
		return nil, err
	}
	label := strings.Trim(hostLabelRE.ReplaceAllString(strings.ToLower(host), "-"), "-.")
	if label == "" {
		label = "server"
	}
	filename := fmt.Sprintf("webor-%s-%s%s", label, runID, BackupFileExt)
	return o.publishExport(staging, filename, args.Password, args.OwnerUID, args.OwnerGID)
}

// BackupImportResult describes an opened backup file.
type BackupImportResult struct {
	Token        string                `json:"token"`
	Hostname     string                `json:"hostname,omitempty"`
	CreatedAt    time.Time             `json:"created_at"`
	WeborVersion string                `json:"webor_version,omitempty"`
	Sites        []backup.ManifestSite `json:"sites"`
	HasPanel     bool                  `json:"has_panel"`
}

func (o *Ops) backupImportRoot() string {
	if o != nil && strings.TrimSpace(o.BackupImportRoot) != "" {
		return o.BackupImportRoot
	}
	return defaultBackupImportRoot
}

// BackupImportPath is where the panel stores an uploaded backup file.
func (o *Ops) BackupImportPath(token string) (string, error) {
	if !exportTokenRE.MatchString(token) {
		return "", fmt.Errorf("invalid token")
	}
	return filepath.Join(o.backupImportRoot(), token+".age"), nil
}

func (o *Ops) importStaging(token string) string {
	return filepath.Join(o.restoreStagingRoot(), "import-"+token)
}

// BackupImportOpen decrypts an uploaded backup file into root-owned staging
// and returns its site list. The upload is deleted once it is unpacked.
func (o *Ops) BackupImportOpen(token, password string) (*BackupImportResult, error) {
	src, err := o.BackupImportPath(token)
	if err != nil {
		return nil, err
	}
	o.sweepStaleImports()
	staging := o.importStaging(token)
	if m, err := backup.ReadManifest(staging); err == nil {
		return importResult(token, m, staging), nil
	}
	if _, err := os.Stat(src); err != nil {
		return nil, fmt.Errorf("uploaded file not found; upload the backup file again")
	}
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return nil, err
	}
	if err := extractEncryptedArchive(src, staging, password); err != nil {
		_ = os.RemoveAll(staging)
		return nil, err
	}
	m, err := backup.ReadManifest(staging)
	if err != nil {
		_ = os.RemoveAll(staging)
		return nil, fmt.Errorf("not a Webor backup file: %w", err)
	}
	_ = os.Remove(src)
	return importResult(token, m, staging), nil
}

func importResult(token string, m *backup.Manifest, root string) *BackupImportResult {
	sitesList := m.Sites
	if sitesList == nil {
		sitesList = []backup.ManifestSite{}
	}
	_, err := os.Stat(filepath.Join(root, "etc", "webor", "config.yaml"))
	return &BackupImportResult{
		Token:        token,
		Hostname:     m.Hostname,
		CreatedAt:    m.CreatedAt,
		WeborVersion: m.WeborVersion,
		Sites:        sitesList,
		HasPanel:     err == nil,
	}
}

// BackupImportRestoreArgs restores sites from an opened backup file.
type BackupImportRestoreArgs struct {
	Token        string
	Sites        []string
	IncludePanel bool
	ConfigPath   string
	StateDir     string
}

// BackupImportRestore applies sites (and optionally panel state) from an
// opened backup file. The unpacked tree stays until discarded or stale.
func (o *Ops) BackupImportRestore(ctx context.Context, args BackupImportRestoreArgs) error {
	if !exportTokenRE.MatchString(args.Token) {
		return fmt.Errorf("invalid token")
	}
	staging := o.importStaging(args.Token)
	if _, err := backup.ReadManifest(staging); err != nil {
		return fmt.Errorf("backup file is no longer open; upload it again")
	}
	cfgPath := args.ConfigPath
	if cfgPath == "" {
		cfgPath = defaultConfigPath
	}
	return o.restoreFromTree(ctx, staging, BackupRestoreArgs{
		Sites:        args.Sites,
		IncludePanel: args.IncludePanel,
		ConfigPath:   cfgPath,
		StateDir:     args.StateDir,
	})
}

// BackupImportDiscard removes an uploaded backup file and its unpacked tree.
func (o *Ops) BackupImportDiscard(token string) error {
	src, err := o.BackupImportPath(token)
	if err != nil {
		return err
	}
	_ = os.Remove(src)
	return os.RemoveAll(o.importStaging(token))
}

func (o *Ops) sweepStaleImports() {
	cutoff := time.Now().Add(-exportStaleAfter)
	if entries, err := os.ReadDir(o.backupImportRoot()); err == nil {
		for _, e := range entries {
			if info, err := e.Info(); err == nil && !info.IsDir() && info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(o.backupImportRoot(), e.Name()))
			}
		}
	}
	if entries, err := os.ReadDir(o.restoreStagingRoot()); err == nil {
		for _, e := range entries {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), "import-") {
				continue
			}
			if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
				_ = os.RemoveAll(filepath.Join(o.restoreStagingRoot(), e.Name()))
			}
		}
	}
}

// extractEncryptedArchive decrypts and unpacks a backup file into destDir.
// Entries may not escape destDir; symlinks are created only after every file
// is written so no entry can be written through one.
func extractEncryptedArchive(src, destDir, password string) error {
	id, err := age.NewScryptIdentity(password)
	if err != nil {
		return err
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	dec, err := age.Decrypt(f, id)
	if err != nil {
		return ErrBackupPassword
	}
	gz, err := gzip.NewReader(dec)
	if err != nil {
		return fmt.Errorf("backup file is damaged: %w", err)
	}
	defer gz.Close()

	root := filepath.Clean(destDir)
	type symlink struct{ target, path string }
	var links []symlink
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("backup file is damaged: %w", err)
		}
		target, err := archiveTarget(root, hdr.Name)
		if err != nil {
			return err
		}
		if target == root {
			continue
		}
		mode := os.FileMode(hdr.Mode) & os.ModePerm
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			_ = os.Chmod(target, mode|0o700)
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode|0o600)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, tr)
			if err := errors.Join(copyErr, out.Close()); err != nil {
				return err
			}
		case tar.TypeSymlink:
			links = append(links, symlink{target: hdr.Linkname, path: target})
		}
	}
	for _, l := range links {
		if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
			return err
		}
		_ = os.Remove(l.path)
		if err := os.Symlink(l.target, l.path); err != nil {
			return err
		}
	}
	return nil
}

func archiveTarget(root, name string) (string, error) {
	rel := filepath.FromSlash(name)
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("unsafe path in backup file: %s", name)
	}
	p := filepath.Join(root, rel)
	if p != root && !strings.HasPrefix(p, root+string(os.PathSeparator)) {
		return "", fmt.Errorf("unsafe path in backup file: %s", name)
	}
	return p, nil
}
