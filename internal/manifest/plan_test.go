package manifest_test

import (
	"strings"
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
			{Name: "api", Path: "/api", Handler: "app", Runtime: "node", Node: "22", Entry: "server.js"},
			{Name: "web", Path: "/", Handler: "static", Spa: true},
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

func TestAcceptsServerDatabaseAndBinary(t *testing.T) {
	f, err := manifest.Parse([]byte(`
version: 1
site: api.example.com
routes:
  - name: web
    path: /
    runtime: binary
    entry: ./cmd/api
databases:
  - name: main
    engine: postgres
jobs:
  - name: worker
    runtime: binary
    entry: ./cmd/worker
cron:
  - name: migrate
    runtime: binary
    entry: ./cmd/migrate
`))
	if err != nil {
		t.Fatal(err)
	}
	if f.Routes[0].Runtime != "binary" || f.Cron[0].Schedule != "" {
		t.Fatalf("parsed: %+v", f)
	}
	plan, err := manifest.Build(f, manifest.State{}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Privileged {
		t.Fatal("postgres and cron should be privileged")
	}
	var sawDB, sawBin, sawJob bool
	for _, a := range plan.Actions {
		switch a.Kind {
		case "create_server_db":
			sawDB = true
		case "create_route":
			if a.Summary == "add binary path web at /" {
				sawBin = true
			}
		case "create_job":
			sawJob = true
		}
	}
	if !sawDB || !sawBin || !sawJob {
		t.Fatalf("actions: %+v", plan.Actions)
	}
}

func TestReplaceStaticWebWithNode(t *testing.T) {
	f, err := manifest.Parse([]byte(`
version: 1
site: example.com
routes:
  - name: web
    path: /
    runtime: node
    node: "22"
    entry: build/index.js
`))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := manifest.Build(f, manifest.State{
		Exists: true,
		Routes: []manifest.StateRoute{{Name: "web", Path: "/", Handler: "static"}},
	}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 1 || plan.Actions[0].Kind != "replace_route" || !plan.Actions[0].Direct {
		t.Fatalf("actions: %+v", plan.Actions)
	}
}

func TestUpdateRouteOnFieldChange(t *testing.T) {
	f, err := manifest.Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	api := manifest.StateRoute{Name: "api", Path: "/api", Handler: "app", Runtime: "node", Node: "22", Entry: "server.js"}
	web := manifest.StateRoute{Name: "web", Path: "/", Handler: "static", Spa: true}
	cases := map[string]func(api, web *manifest.StateRoute){
		"path":    func(a, _ *manifest.StateRoute) { a.Path = "/v1" },
		"spa":     func(_, w *manifest.StateRoute) { w.Spa = false },
		"node":    func(a, _ *manifest.StateRoute) { a.Node = "20" },
		"entry":   func(a, _ *manifest.StateRoute) { a.Entry = "old.js" },
		"runtime": func(a, _ *manifest.StateRoute) { a.Runtime, a.Node, a.Entry = "binary", "", "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			a, w := api, web
			mutate(&a, &w)
			plan, err := manifest.Build(f, manifest.State{
				Exists:    true,
				Routes:    []manifest.StateRoute{a, w},
				Databases: []string{"main"},
			}, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(plan.Actions) != 1 || plan.Actions[0].Kind != "update_route" || !plan.Actions[0].Direct || plan.Privileged {
				t.Fatalf("actions: %+v", plan.Actions)
			}
			if !strings.Contains(plan.Actions[0].Summary, name) {
				t.Fatalf("summary %q does not mention %s", plan.Actions[0].Summary, name)
			}
		})
	}
}

func TestBinaryRouteIgnoresBuildEntry(t *testing.T) {
	f, err := manifest.Parse([]byte("version: 1\nsite: example.com\nroutes:\n  - name: web\n    path: /\n    runtime: binary\n    entry: ./cmd/api\n"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := manifest.Build(f, manifest.State{
		Exists: true,
		Routes: []manifest.StateRoute{{Name: "web", Path: "/", Handler: "app", Runtime: "binary"}},
	}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 0 {
		t.Fatalf("actions: %+v", plan.Actions)
	}
}

func TestRouteNameMatchesConfig(t *testing.T) {
	if _, err := manifest.Parse([]byte("version: 1\nsite: example.com\nroutes:\n  - name: 2fa\n    path: /2fa\n    static: dist\n")); err != nil {
		t.Fatalf("digit-leading route name rejected: %v", err)
	}
}

func TestChildCannotDeclareDatabase(t *testing.T) {
	_, err := manifest.Parse([]byte("version: 1\nsite: api.example.com\nparent: example.com\ndatabases:\n  - name: main\n    engine: postgres\n"))
	if err == nil {
		t.Fatal("expected child database to be rejected")
	}
}
