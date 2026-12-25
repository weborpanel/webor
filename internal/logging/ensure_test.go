package logging_test

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/weborpanel/webor/internal/logging"
	"github.com/weborpanel/webor/internal/sites"
)

func TestEnsureSiteLogsDirWithoutSiteUserUsesCaddyGroup(t *testing.T) {
	prev := sites.RootDir
	t.Cleanup(func() { sites.RootDir = prev })
	sites.RootDir = t.TempDir()

	domain := "fern-valley.example.com"
	if _, err := user.Lookup(sites.Username(domain)); err == nil {
		t.Skip("site user exists on this host")
	}
	if err := logging.EnsureSiteLogsDir(domain); err != nil {
		t.Fatal(err)
	}

	access := filepath.Join(sites.Logs(domain), "access.log")
	info, err := os.Stat(access)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o660 {
		t.Fatalf("access.log mode %o", info.Mode().Perm())
	}

	g, err := user.LookupGroup("caddy")
	if err != nil {
		return
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("missing stat sys")
	}
	wantGID, err := strconv.Atoi(g.Gid)
	if err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 && int(st.Gid) != wantGID {
		t.Fatalf("access.log gid=%d want caddy gid %d", st.Gid, wantGID)
	}

	dirInfo, err := os.Stat(sites.Logs(domain))
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o775 {
		t.Fatalf("logs dir mode %o", dirInfo.Mode().Perm())
	}
	if os.Geteuid() == 0 {
		dst, ok := dirInfo.Sys().(*syscall.Stat_t)
		if !ok {
			t.Fatal("missing dir stat sys")
		}
		if int(dst.Gid) != wantGID {
			t.Fatalf("logs dir gid=%d want caddy gid %d", dst.Gid, wantGID)
		}
	}
}
