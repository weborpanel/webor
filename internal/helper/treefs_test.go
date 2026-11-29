package helper_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/weborpanel/webor/internal/helper"
	"github.com/weborpanel/webor/internal/sites"
)

func TestListTreeDirCronsAndLogsWriteGate(t *testing.T) {
	prev := sites.RootDir
	t.Cleanup(func() { sites.RootDir = prev })
	sites.RootDir = t.TempDir()
	domain := "treefs.example.com"
	ops := helper.DefaultOps()

	if err := sites.EnsureTreeDir(domain, sites.TreeCrons); err != nil {
		t.Fatal(err)
	}
	job := filepath.Join(sites.CronsRoot(domain), "seed")
	if err := os.MkdirAll(job, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(job, "run.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	entries, err := ops.ListTreeDir(domain, sites.TreeCrons, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != "seed" {
		t.Fatalf("entries=%+v", entries)
	}

	if err := ops.WriteTreeFile(domain, sites.TreeLogs, "x.txt", []byte("no")); err == nil {
		t.Fatal("expected logs write reject")
	}
	if err := sites.EnsureTreeDir(domain, sites.TreeLogs); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sites.Logs(domain), "access.log"), []byte("line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ops.DeleteTreePath(domain, sites.TreeLogs, "access.log", false); err != nil {
		t.Fatal("delete on logs should work:", err)
	}
}
