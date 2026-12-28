package main

import (
	"strings"
	"testing"
	"time"

	"github.com/weborpanel/webor/internal/ipc"
)

func TestTermSafe(t *testing.T) {
	cases := map[string]string{
		"shop.example.com":      "shop.example.com",
		"ok\x1b[2K\rharmless":   `ok\x1b[2K\x0dharmless`,
		"a\u009bb":              `a\x9bb`,
		"evil\u202emoc.elpmaxe": `evil\u202emoc.elpmaxe`,
		"zero\u200bwidth":       `zero\u200bwidth`,
		"bad\xffutf8":           "bad\uFFFDutf8",
		"café, ünïcode stays":   "café, ünïcode stays",
		"line1\nline2\ttab":     `line1\x0aline2\x09tab`,
	}
	for in, want := range cases {
		if got := termSafe(in); got != want {
			t.Errorf("termSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestApprovalPlanDescribesRestore(t *testing.T) {
	a := approvalInfo{
		Operation: ipc.OpBackupImportRestore,
		ArgsJSON:  `{"token":"0123456789abcdef0123456789abcdef","sites":["shop.example.test","blog.example.test"],"include_panel":true}`,
	}
	plan := strings.Join(approvalPlan(a.Operation, a.args()), "\n")
	for _, want := range []string{
		"Restore uploaded backup file 0123456789abcdef0123456789abcdef",
		"Replace files and databases of shop.example.test",
		"Replace files and databases of blog.example.test",
		"Replace panel settings",
	} {
		if !strings.Contains(plan, want) {
			t.Errorf("plan missing %q:\n%s", want, plan)
		}
	}
	if got := approvalHeadline(a); got != "Restore from uploaded backup file — shop.example.test, blog.example.test" {
		t.Errorf("headline = %q", got)
	}
}

func TestApprovalPlanPrefersManifestLines(t *testing.T) {
	args := map[string]any{"site": "x.test", "lines": []any{"create Valkey", "add route /api"}}
	got := approvalPlan("ApplyManifest", args)
	if len(got) != 2 || got[0] != "create Valkey" {
		t.Fatalf("plan = %v", got)
	}
}

func TestApprovalPlanUnknownOpListsArgs(t *testing.T) {
	got := approvalPlan("SomethingNew", map[string]any{"b": 2.0, "a": "x"})
	if len(got) != 2 || got[0] != `a: "x"` || got[1] != "b: 2" {
		t.Fatalf("plan = %v", got)
	}
}

func TestHeadlineEscapesPanelText(t *testing.T) {
	a := approvalInfo{Operation: ipc.OpDeleteSiteUser, ArgsJSON: `{"domain":"x.test\u001b[8m"}`}
	if got := approvalHeadline(a); strings.ContainsRune(got, 0x1b) {
		t.Fatalf("raw escape in headline: %q", got)
	}
}

func TestRelTime(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if got := relTime("2026-01-01T11:58:00Z", now); got != "2m ago" {
		t.Errorf("past = %q", got)
	}
	if got := relTime("2026-01-01T12:13:30Z", now); got != "in 13m" {
		t.Errorf("future = %q", got)
	}
}
