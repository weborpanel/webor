package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/weborpanel/webor/internal/audit"
	"github.com/weborpanel/webor/internal/auth"
	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/helper"
	"github.com/weborpanel/webor/internal/ipc"
	"github.com/weborpanel/webor/internal/version"
)

func main() {
	socket := flag.String("socket", ipc.DefaultSocketPath, "Unix socket path for helper IPC")
	stateDir := flag.String("state-dir", config.DefaultStateDir, "runtime state directory (SQLite)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.Version)
		return
	}

	db, err := config.OpenDB(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open state db: %v\n", err)
		os.Exit(1)
	}
	defer db.Close()

	store := &auth.Store{DB: db}
	alog := &audit.Logger{DB: db}
	ops := helper.DefaultOps()
	ops.StateDir = *stateDir
	_ = ops.EnsureLogrotateSchedule()
	// Refresh host units every start; full site/Caddy migrate once per version.
	if err := ops.EnsureSystemUnits(); err != nil {
		fmt.Fprintf(os.Stderr, "ensure system units: %v\n", err)
	}
	if err := ops.PostUpdateMigrateIfNeeded("", *stateDir); err != nil {
		fmt.Fprintf(os.Stderr, "post-update migrate: %v\n", err)
	}
	go runTrashJanitor(ops)
	srv := ipc.NewServer(*socket, ipc.Handlers(ops, store, alog))
	fmt.Fprintf(os.Stderr, "webor-helper %s (state=%s)\n", version.Version, *stateDir)
	if err := srv.ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// runTrashJanitor purges expired site trash and stale staged zips: once at
// startup (after a short delay) and then hourly.
func runTrashJanitor(ops *helper.Ops) {
	sweep := func() {
		n, err := ops.ExpireTrash(time.Now())
		if err != nil {
			log.Printf("trash janitor: %v", err)
			return
		}
		if n > 0 {
			log.Printf("trash janitor: removed %d expired item(s)", n)
		}
	}
	time.Sleep(30 * time.Second)
	sweep()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for range t.C {
		sweep()
	}
}
