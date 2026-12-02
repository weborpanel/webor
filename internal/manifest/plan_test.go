package manifest_test

import (
	"testing"

	"github.com/weborpanel/webor/internal/manifest"
)

const sample = `
version: 1
site: example.com
routes:
  - name: web
    path: /
    static: dist
    spa: true
  - name: api
    path: /api
    runtime: node
    node: "22"
    entry: server.js
    root: api
databases:
  - name: main
    engine: sqlite
`

func TestHashStableAndSecondApplyEmpty(t *testing.T) {
	f, err := manifest.Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	st := manifest.State{}
	a, err := manifest.Build(f, st, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := manifest.Build(f, st, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if a.Hash == "" || a.Hash != b.Hash {
		t.Fatalf("hash %q %q", a.Hash, b.Hash)
	}
	done := manifest.State{
		Exists: true,
		Routes: []manifest.StateRoute{
			{Name: "api", Path: "/api", Handler: "app"},
			{Name: "web", Path: "/", Handler: "static"},
		},
		Databases: []string{"main"},
	}
	again, err := manifest.Build(f, done, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Actions) != 0 {
		t.Fatalf("second apply actions: %+v", again.Actions)
	}
}

func TestPruneKeepsUnlessAsked(t *testing.T) {
	f, err := manifest.Parse([]byte("version: 1\nsite: example.com\nroutes:\n  - name: web\n    path: /\n    static: dist\n"))
	if err != nil {
		t.Fatal(err)
	}
	st := manifest.State{Exists: true, Cron: []string{"cleanup"}, Databases: []string{"main"}}
	plain, err := manifest.Build(f, st, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range plain.Actions {
		if a.Kind == "prune_cron" || a.Kind == "prune_database" {
			t.Fatalf("prune without flag: %+v", a)
		}
	}
	pruned, err := manifest.Build(f, st, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var sawCron, sawDB bool
	for _, a := range pruned.Actions {
		if a.Kind == "prune_cron" {
			sawCron = true
			if a.Summary == "" || a.Direct {
				t.Fatalf("cron prune: %+v", a)
			}
		}
		if a.Kind == "prune_database" {
			sawDB = true
		}
	}
	if !sawCron || !sawDB {
		t.Fatalf("missing prune actions: %+v", pruned.Actions)
	}
}

func TestRejectsServerDatabase(t *testing.T) {
	_, err := manifest.Parse([]byte("version: 1\nsite: example.com\ndatabases:\n  - name: main\n    engine: postgres\n"))
	if err == nil {
		t.Fatal("expected postgres to be rejected")
	}
}
