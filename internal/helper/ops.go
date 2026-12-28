// Package helper implements privileged operations for webor-helper.
package helper

// Ops holds runtime options for privileged apply functions.
type Ops struct {
	CaddyAdminURL string
	CaddyLastGood string
	// Backup path overrides (tests / lab). Empty = production defaults.
	BackupEnvPath      string
	BackupStagingRoot  string
	RestoreStagingRoot string
	BackupExportRoot   string // staged encrypted downloads; empty = /var/lib/webor/backup-exports
	BackupImportRoot   string // uploaded backup files; empty = /var/lib/webor/backup-imports
	ResticBin          string
	SitesRootOverride  string // when set, sites.RootDir is not used; see backup tests
	// UploadsRoot overrides /var/lib/webor/uploads (staged zips). Tests only.
	UploadsRoot string
	// TrashMaxBytes overrides the per-site trash cap (default 1 GiB).
	TrashMaxBytes int64
	// StateDir is the panel state directory. Empty means /var/lib/webor.
	StateDir string
}

// DefaultOps returns production defaults.
func DefaultOps() *Ops {
	return &Ops{}
}
