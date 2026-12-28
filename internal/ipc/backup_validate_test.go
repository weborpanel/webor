package ipc_test

import (
	"testing"

	"github.com/weborpanel/webor/internal/ipc"
)

func TestValidateBackupRestoreArgs(t *testing.T) {
	err := ipc.ValidateBackupRestoreArgs(ipc.BackupRestoreArgs{
		SnapshotID: "abc",
		Sites:      []string{"example.com"},
	})
	if err == nil {
		t.Fatal("expected approval_id required")
	}
	err = ipc.ValidateBackupRestoreArgs(ipc.BackupRestoreArgs{
		ApprovalID: "a1",
		SnapshotID: "abc",
		Sites:      []string{"example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = ipc.ValidateBackupRestoreArgs(ipc.BackupRestoreArgs{
		ApprovalID: "a1",
		SnapshotID: "abc",
	})
	if err == nil {
		t.Fatal("expected sites or panel")
	}
}

func TestValidateBackupSnapshotSitesArgs(t *testing.T) {
	err := ipc.ValidateBackupSnapshotSitesArgs(ipc.BackupSnapshotSitesArgs{})
	if err == nil {
		t.Fatal("expected snapshot_id required")
	}
	err = ipc.ValidateBackupSnapshotSitesArgs(ipc.BackupSnapshotSitesArgs{SnapshotID: "not a snapshot"})
	if err == nil {
		t.Fatal("expected invalid snapshot_id")
	}
	err = ipc.ValidateBackupSnapshotSitesArgs(ipc.BackupSnapshotSitesArgs{SnapshotID: "abcdef12"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestValidateBackupExportArgs(t *testing.T) {
	err := ipc.ValidateBackupExportArgs(ipc.BackupExportArgs{SnapshotID: "abcd1234"})
	if err == nil {
		t.Fatal("expected sites or panel")
	}
	err = ipc.ValidateBackupExportArgs(ipc.BackupExportArgs{
		SnapshotID: "not a snapshot",
		All:        true,
	})
	if err == nil {
		t.Fatal("expected invalid snapshot_id")
	}
	err = ipc.ValidateBackupExportArgs(ipc.BackupExportArgs{
		SnapshotID: "abcdef1234567890",
		All:        true,
	})
	if err == nil {
		t.Fatal("expected password required")
	}
	err = ipc.ValidateBackupExportArgs(ipc.BackupExportArgs{
		SnapshotID: "abcdef1234567890",
		All:        true,
		Password:   "long-enough",
	})
	if err != nil {
		t.Fatal(err)
	}
	err = ipc.ValidateBackupExportArgs(ipc.BackupExportArgs{
		SnapshotID: "abcdef1234567890",
		Sites:      []string{"example.com"},
		Password:   "long-enough",
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestValidateBackupImportArgs(t *testing.T) {
	token := "0123456789abcdef0123456789abcdef"
	if err := ipc.ValidateBackupImportOpenArgs(ipc.BackupImportOpenArgs{Token: "../x", Password: "pw"}); err == nil {
		t.Fatal("expected invalid token")
	}
	if err := ipc.ValidateBackupImportOpenArgs(ipc.BackupImportOpenArgs{Token: token}); err == nil {
		t.Fatal("expected password required")
	}
	if err := ipc.ValidateBackupImportRestoreArgs(ipc.BackupImportRestoreArgs{Token: token, Sites: []string{"example.com"}}); err == nil {
		t.Fatal("expected approval required")
	}
	if err := ipc.ValidateBackupImportRestoreArgs(ipc.BackupImportRestoreArgs{
		Token: token, Sites: []string{"bad domain"}, ApprovalID: "ap",
	}); err == nil {
		t.Fatal("expected invalid site")
	}
	if err := ipc.ValidateBackupImportRestoreArgs(ipc.BackupImportRestoreArgs{
		Token: token, Sites: []string{"example.com"}, ApprovalID: "ap",
	}); err != nil {
		t.Fatal(err)
	}
	if err := ipc.ValidateBackupExportFileArgs(ipc.BackupExportFileArgs{Password: "short"}); err == nil {
		t.Fatal("expected short password rejected")
	}
}
