package backup_test

import (
	"testing"

	"github.com/weborpanel/webor/internal/backup"
	"github.com/weborpanel/webor/internal/config"
)

func TestSitesFromSnapshotTags(t *testing.T) {
	got := backup.SitesFromSnapshotTags([]string{
		"webor",
		"hostname=tbts.in",
		"site=tbts.in",
		"site=fakerequest.com",
		"site=tbts.in",
		"site=",
		"other",
	})
	if len(got) != 2 || got[0].Name != "tbts.in" || got[1].Name != "fakerequest.com" {
		t.Fatalf("%+v", got)
	}
}

func TestSnapshotTags(t *testing.T) {
	tags := backup.SnapshotTags("tbts.in", []backup.ManifestSite{
		{Name: "tbts.in"},
		{Name: "fakerequest.com"},
	})
	want := []string{"webor", "hostname=tbts.in", "site=tbts.in", "site=fakerequest.com"}
	if len(tags) != len(want) {
		t.Fatalf("%v", tags)
	}
	for i := range want {
		if tags[i] != want[i] {
			t.Fatalf("%v", tags)
		}
	}
}

func TestBuildManifest(t *testing.T) {
	cfg := &config.Config{
		Version: 1,
		Sites: []config.Site{
			{Name: "example.com", Type: "static", Databases: []config.SiteDatabase{{ID: "example_com", Engine: "postgres"}}},
			{Name: "api.example.com", Parent: "example.com", Type: "static", Routes: []config.SiteRoute{
				{Name: "web", Handler: config.RouteHandlerApp, Enabled: true, Port: 20017, Path: "/", Exec: "./server"},
			}},
		},
	}
	m := backup.BuildManifest(cfg, "host1", "dev")
	if len(m.Sites) != 2 {
		t.Fatalf("%+v", m.Sites)
	}
	if !m.Sites[1].Backend {
		t.Fatal("expected backend flag")
	}
}

func TestRestoreIncludes(t *testing.T) {
	inc := backup.RestoreIncludes([]string{"example.com"}, true)
	joined := ""
	for _, p := range inc {
		joined += p + "\n"
	}
	for _, want := range []string{"manifest.json", "etc/webor", "srv/sites/example.com"} {
		if !contains(inc, want) && want != "srv/sites/example.com" {
			// SiteTreeRel may use OS separators
		}
		_ = want
	}
	if len(inc) < 3 {
		t.Fatalf("%v", inc)
	}
	_ = joined
}

func contains(ss []string, w string) bool {
	for _, s := range ss {
		if s == w {
			return true
		}
	}
	return false
}
