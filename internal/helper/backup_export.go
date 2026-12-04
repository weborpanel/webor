package helper

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/weborpanel/webor/internal/backup"
	"github.com/weborpanel/webor/internal/config"
)

const (
	defaultBackupExportRoot = "/var/lib/webor/backup-exports"
	exportStaleAfter        = 6 * time.Hour
)

var exportTokenRE = regexp.MustCompile(`^[a-f0-9]{32}$`)

// BackupExportArgs selects what to pack from a restic snapshot.
type BackupExportArgs struct {
	SnapshotID   string
	Sites        []string
	IncludePanel bool
	All          bool
	ConfigPath   string
	// OwnerUID and OwnerGID receive the archive (and its directory) so the panel user can read it.
	// Zero means leave ownership and share the file with the webor group.
	OwnerUID int
	OwnerGID int
}

// BackupExportResult is a staged tar.gz ready for one download.
type BackupExportResult struct {
	Token    string `json:"token"`
	Filename string `json:"filename"`
	Bytes    int64  `json:"bytes"`
}

func (o *Ops) backupExportRoot() string {
	if o != nil && strings.TrimSpace(o.BackupExportRoot) != "" {
		return o.BackupExportRoot
	}
	return defaultBackupExportRoot
}

// BackupExportDir is the directory that holds staged download archives.
func (o *Ops) BackupExportDir() string { return o.backupExportRoot() }

// BackupExport restores a snapshot into a temporary tree and writes a tar.gz
// the panel can stream. All packs the whole snapshot; otherwise sites and
// includePanel follow the same paths as restore.
func (o *Ops) BackupExport(ctx context.Context, args BackupExportArgs) (*BackupExportResult, error) {
	snapID := strings.TrimSpace(args.SnapshotID)
	if snapID == "" {
		return nil, fmt.Errorf("snapshot_id is required")
	}
	if !args.All && len(args.Sites) == 0 && !args.IncludePanel {
		return nil, fmt.Errorf("select at least one site or include panel state")
	}
	if !o.resticOK() {
		return nil, fmt.Errorf("restic not installed; run: %s", resticInstallHint())
	}
	cfgPath := args.ConfigPath
	if cfgPath == "" {
		cfgPath = defaultConfigPath
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	client, err := o.resticClient(cfg)
	if err != nil {
		return nil, err
	}

	exportDir := o.backupExportRoot()
	if err := os.MkdirAll(exportDir, 0o711); err != nil {
		return nil, err
	}
	applyExportDirOwner(exportDir, args.OwnerUID, args.OwnerGID)
	sweepStaleExports(exportDir)

	runID := time.Now().UTC().Format("20060102T150405Z")
	staging := filepath.Join(o.restoreStagingRoot(), "export-"+runID)
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(staging)

	var includes []string
	if !args.All {
		includes = backup.RestoreIncludes(args.Sites, args.IncludePanel)
	}
	if err := client.Restore(ctx, snapID, staging, includes); err != nil {
		return nil, err
	}
	_, snapRoot, err := backup.FindManifest(staging)
	if err != nil {
		return nil, fmt.Errorf("snapshot %s: %w", snapID, err)
	}

	token, err := newExportToken()
	if err != nil {
		return nil, err
	}
	short := snapID
	if len(short) > 8 {
		short = short[:8]
	}
	filename := fmt.Sprintf("webor-%s-%s.tar.gz", short, runID)
	dest := filepath.Join(exportDir, token+".tar.gz")
	if err := writeTarGz(snapRoot, dest); err != nil {
		_ = os.Remove(dest)
		return nil, err
	}
	metaPath := filepath.Join(exportDir, token+".json")
	metaRaw, _ := json.Marshal(map[string]string{"filename": filename})
	if err := os.WriteFile(metaPath, append(metaRaw, '\n'), 0o600); err != nil {
		_ = os.Remove(dest)
		return nil, err
	}
	applyExportOwner(dest, args.OwnerUID, args.OwnerGID)
	applyExportOwner(metaPath, args.OwnerUID, args.OwnerGID)

	st, err := os.Stat(dest)
	if err != nil {
		_ = os.Remove(dest)
		_ = os.Remove(metaPath)
		return nil, err
	}
	return &BackupExportResult{Token: token, Filename: filename, Bytes: st.Size()}, nil
}

// OpenBackupExport resolves a download token to its archive path and filename.
func (o *Ops) OpenBackupExport(token string) (string, string, error) {
	if !exportTokenRE.MatchString(token) {
		return "", "", fmt.Errorf("invalid token")
	}
	dir := o.backupExportRoot()
	path := filepath.Join(dir, token+".tar.gz")
	cleanDir := filepath.Clean(dir)
	cleanPath := filepath.Clean(path)
	if cleanPath != cleanDir && !strings.HasPrefix(cleanPath, cleanDir+string(os.PathSeparator)) {
		return "", "", fmt.Errorf("invalid token")
	}
	if _, err := os.Stat(path); err != nil {
		return "", "", err
	}
	filename := "webor-backup.tar.gz"
	if raw, err := os.ReadFile(filepath.Join(dir, token+".json")); err == nil {
		var meta struct {
			Filename string `json:"filename"`
		}
		if json.Unmarshal(raw, &meta) == nil {
			filename = safeTarName(meta.Filename)
		}
	}
	return path, filename, nil
}

// RemoveBackupExport deletes a staged archive and its filename sidecar.
func (o *Ops) RemoveBackupExport(token string) {
	if !exportTokenRE.MatchString(token) {
		return
	}
	dir := o.backupExportRoot()
	_ = os.Remove(filepath.Join(dir, token+".tar.gz"))
	_ = os.Remove(filepath.Join(dir, token+".json"))
}

func newExportToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func safeTarName(raw string) string {
	raw = filepath.Base(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	if raw == "" || raw == "." || raw == ".." {
		return "webor-backup.tar.gz"
	}
	if !strings.HasSuffix(strings.ToLower(raw), ".tar.gz") {
		return "webor-backup.tar.gz"
	}
	return raw
}

func applyExportDirOwner(dir string, uid, gid int) {
	if uid > 0 && os.Chown(dir, uid, gid) == nil {
		_ = os.Chmod(dir, 0o700)
		return
	}
	shareWithPanel(dir, 0o750)
}

func applyExportOwner(path string, uid, gid int) {
	if uid > 0 && os.Chown(path, uid, gid) == nil {
		_ = os.Chmod(path, 0o600)
		return
	}
	shareWithPanel(path, 0o640)
}

func sweepStaleExports(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-exportStaleAfter)
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || info.IsDir() {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func writeTarGz(srcDir, dest string) error {
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	walkErr := filepath.Walk(srcDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		name := filepath.ToSlash(rel)
		link := ""
		if info.Mode()&os.ModeSymlink != 0 {
			link, err = os.Readlink(path)
			if err != nil {
				return err
			}
		}
		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		hdr.Name = name
		if info.IsDir() && !strings.HasSuffix(hdr.Name, "/") {
			hdr.Name += "/"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, in)
		closeErr := in.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	tarErr := tw.Close()
	gzErr := gz.Close()
	fErr := f.Close()
	if walkErr != nil {
		_ = os.Remove(dest)
		return walkErr
	}
	if tarErr != nil {
		_ = os.Remove(dest)
		return tarErr
	}
	if gzErr != nil {
		_ = os.Remove(dest)
		return gzErr
	}
	if fErr != nil {
		_ = os.Remove(dest)
		return fErr
	}
	return nil
}
