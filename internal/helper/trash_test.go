package helper_test

import (
	"archive/zip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/weborpanel/webor/internal/helper"
	"github.com/weborpanel/webor/internal/sites"
)

func trashFixture(t *testing.T) (*helper.Ops, string) {
	t.Helper()
	prev := sites.RootDir
	t.Cleanup(func() { sites.RootDir = prev })
	sites.RootDir = t.TempDir()
	domain := "trash.example.com"
	ops := &helper.Ops{UploadsRoot: t.TempDir()}
	if err := sites.EnsureTreeDir(domain, sites.TreePublic); err != nil {
		t.Fatal(err)
	}
	return ops, domain
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func TestTrashAndRestore(t *testing.T) {
	ops, d := trashFixture(t)
	pub := sites.Public(d)
	writeFile(t, filepath.Join(pub, "a.txt"), "aaa")
	writeFile(t, filepath.Join(pub, "dir", "sub", "b.txt"), "bbbb")

	res, err := ops.TrashTreePaths(d, sites.TreePublic, []string{"a.txt", "dir", "missing.txt"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !res[0].OK || !res[1].OK || res[2].OK {
		t.Fatalf("results=%+v", res)
	}
	if exists(filepath.Join(pub, "a.txt")) || exists(filepath.Join(pub, "dir")) {
		t.Fatal("items should be gone from public")
	}
	// .trash must not be reachable through any tree listing.
	entries, err := ops.ListTreeDir(d, sites.TreePublic, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name, ".trash") {
			t.Fatal("trash leaked into public listing")
		}
	}

	items, err := ops.ListTrash(d)
	if err != nil || len(items) != 2 {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	var dirItem helper.TrashItem
	for _, it := range items {
		if it.Name == "dir" {
			dirItem = it
		}
	}
	if dirItem.Type != "dir" || dirItem.Size != 4 || dirItem.OrigPath != "dir" || dirItem.Tree != sites.TreePublic {
		t.Fatalf("dirItem=%+v", dirItem)
	}
	if dirItem.ExpiresAt-dirItem.DeletedAt != int64(helper.TrashRetention.Seconds()) {
		t.Fatalf("retention wrong: %+v", dirItem)
	}

	// Conflict: recreate a.txt before restoring.
	writeFile(t, filepath.Join(pub, "a.txt"), "new")
	ids := []string{items[0].ID, items[1].ID}
	rr, err := ops.RestoreTrash(d, ids)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rr {
		if !r.OK {
			t.Fatalf("restore: %+v", rr)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(pub, "a.txt")); string(b) != "new" {
		t.Fatal("existing file must not be overwritten")
	}
	if b, _ := os.ReadFile(filepath.Join(pub, "a (restored).txt")); string(b) != "aaa" {
		t.Fatal("conflicting item should restore under a new name")
	}
	if b, _ := os.ReadFile(filepath.Join(pub, "dir", "sub", "b.txt")); string(b) != "bbbb" {
		t.Fatal("dir not restored")
	}
	if left, _ := ops.ListTrash(d); len(left) != 0 {
		t.Fatalf("trash should be empty: %+v", left)
	}
}

func TestTrashRestoreRecreatesMissingParent(t *testing.T) {
	ops, d := trashFixture(t)
	pub := sites.Public(d)
	writeFile(t, filepath.Join(pub, "x", "y", "f.txt"), "f")
	if _, err := ops.TrashTreePaths(d, sites.TreePublic, []string{"x/y/f.txt"}, false); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(pub, "x")); err != nil {
		t.Fatal(err)
	}
	items, _ := ops.ListTrash(d)
	rr, _ := ops.RestoreTrash(d, []string{items[0].ID})
	if !rr[0].OK || rr[0].Path != "x/y/f.txt" {
		t.Fatalf("rr=%+v", rr)
	}
	if !exists(filepath.Join(pub, "x", "y", "f.txt")) {
		t.Fatal("not restored")
	}
}

func TestTrashRules(t *testing.T) {
	ops, d := trashFixture(t)
	pub := sites.Public(d)
	writeFile(t, filepath.Join(pub, "full", "f.txt"), "1")

	// logs tree is never trashed.
	if _, err := ops.TrashTreePaths(d, sites.TreeLogs, []string{"a.log"}, false); err == nil {
		t.Fatal("logs must reject trash")
	}
	// Traversal and tree root are per-item errors.
	res, err := ops.TrashTreePaths(d, sites.TreePublic, []string{"../x", "full"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if res[0].OK {
		t.Fatal("traversal must fail")
	}
	if res[1].OK || !strings.Contains(res[1].Error, "not empty") {
		t.Fatalf("non-recursive trash of non-empty dir: %+v", res[1])
	}
	if !exists(filepath.Join(pub, "full", "f.txt")) {
		t.Fatal("failed trash must leave source intact")
	}
	if _, err := ops.TrashTreePaths(d, sites.TreePublic, nil, false); err == nil {
		t.Fatal("empty paths must error")
	}
}

func TestTrashCap(t *testing.T) {
	ops, d := trashFixture(t)
	ops.TrashMaxBytes = 10
	pub := sites.Public(d)
	writeFile(t, filepath.Join(pub, "a"), "123456")
	writeFile(t, filepath.Join(pub, "b"), "123456")
	res, err := ops.TrashTreePaths(d, sites.TreePublic, []string{"a", "b"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !res[0].OK {
		t.Fatalf("first should fit: %+v", res)
	}
	if res[1].OK || !strings.Contains(res[1].Error, "trash is full") {
		t.Fatalf("second should exceed cap: %+v", res[1])
	}
	if !exists(filepath.Join(pub, "b")) {
		t.Fatal("rejected item must remain in place")
	}
}

func TestPurgeEmptyAndExpire(t *testing.T) {
	ops, d := trashFixture(t)
	pub := sites.Public(d)
	for _, n := range []string{"a", "b", "c"} {
		writeFile(t, filepath.Join(pub, n), n)
	}
	if _, err := ops.TrashTreePaths(d, sites.TreePublic, []string{"a", "b", "c"}, false); err != nil {
		t.Fatal(err)
	}
	items, _ := ops.ListTrash(d)
	if len(items) != 3 {
		t.Fatalf("items=%d", len(items))
	}

	pr, _ := ops.PurgeTrash(d, []string{items[0].ID, strings.Repeat("0", 32), "../etc"})
	if !pr[0].OK || pr[1].OK || pr[2].OK {
		t.Fatalf("purge=%+v", pr)
	}

	// Age one item past expiry by rewriting its meta.
	items, _ = ops.ListTrash(d)
	n, err := ops.ExpireTrash(time.Now().Add(helper.TrashRetention + time.Hour))
	if err != nil || n != 2 {
		t.Fatalf("expire n=%d err=%v items=%+v", n, err, items)
	}
	if left, _ := ops.ListTrash(d); len(left) != 0 {
		t.Fatalf("left=%+v", left)
	}

	// Not expired yet -> kept; EmptyTrash clears.
	writeFile(t, filepath.Join(pub, "d"), "d")
	_, _ = ops.TrashTreePaths(d, sites.TreePublic, []string{"d"}, false)
	if n, _ := ops.ExpireTrash(time.Now()); n != 0 {
		t.Fatalf("fresh item expired: %d", n)
	}
	if n, err := ops.EmptyTrash(d); err != nil || n != 1 {
		t.Fatalf("empty n=%d err=%v", n, err)
	}
}

func TestExpireSweepsStaleZipStaging(t *testing.T) {
	ops, d := trashFixture(t)
	stage := filepath.Join(ops.UploadsRoot, d)
	old := filepath.Join(stage, "zip-"+strings.Repeat("a", 32)+".zip")
	fresh := filepath.Join(stage, "zip-"+strings.Repeat("b", 32)+".zip")
	other := filepath.Join(stage, "extract-keep.zip")
	for _, p := range []string{old, fresh, other} {
		writeFile(t, p, "x")
	}
	past := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(old, past, past)
	_ = os.Chtimes(other, past, past)
	if _, err := ops.ExpireTrash(time.Now()); err != nil {
		t.Fatal(err)
	}
	if exists(old) || !exists(fresh) || !exists(other) {
		t.Fatalf("old=%v fresh=%v other=%v", exists(old), exists(fresh), exists(other))
	}
}

func zipNames(t *testing.T, path string) []string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var out []string
	for _, f := range zr.File {
		out = append(out, f.Name)
	}
	sort.Strings(out)
	return out
}

func TestZipTreePaths(t *testing.T) {
	ops, d := trashFixture(t)
	pub := sites.Public(d)
	writeFile(t, filepath.Join(pub, "docs", "a.txt"), "hello")
	writeFile(t, filepath.Join(pub, "docs", "sub", "b.png"), "png")
	writeFile(t, filepath.Join(pub, "top.txt"), "top")
	// Symlink escape must be skipped, not followed.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	writeFile(t, outside, "secret")
	if err := os.Symlink(outside, filepath.Join(pub, "docs", "link.txt")); err != nil {
		t.Fatal(err)
	}

	res, err := ops.ZipTreePaths(d, sites.TreePublic, "", []string{"docs", "top.txt"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !helper.ValidZipToken(res.Token) || res.Filename != "public.zip" || res.Size <= 0 {
		t.Fatalf("res=%+v", res)
	}
	staged := filepath.Join(ops.UploadsRoot, d, helper.ZipStagedName(res.Token))
	got := zipNames(t, staged)
	want := []string{"docs/", "docs/a.txt", "docs/sub/", "docs/sub/b.png", "top.txt"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v want %v", got, want)
	}
	for _, n := range got {
		if strings.Contains(n, "link") || strings.Contains(n, "secret") {
			t.Fatalf("symlink leaked into zip: %v", got)
		}
	}

	// Single name -> named after it; subdir listing.
	res, err = ops.ZipTreePaths(d, sites.TreePublic, "docs", []string{"sub"}, "")
	if err != nil || res.Filename != "sub.zip" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	got = zipNames(t, filepath.Join(ops.UploadsRoot, d, helper.ZipStagedName(res.Token)))
	if strings.Join(got, ",") != "sub/,sub/b.png" {
		t.Fatalf("got %v", got)
	}
}

func TestZipTreePathsRejectsBadInput(t *testing.T) {
	ops, d := trashFixture(t)
	pub := sites.Public(d)
	writeFile(t, filepath.Join(pub, "a.txt"), "a")
	for _, names := range [][]string{{"../a.txt"}, {"x/y"}, {".."}, {""}, {"missing"}} {
		if _, err := ops.ZipTreePaths(d, sites.TreePublic, "", names, ""); err == nil {
			t.Fatalf("names %v should fail", names)
		}
	}
	if _, err := ops.ZipTreePaths(d, sites.TreePublic, "../..", []string{"a.txt"}, ""); err == nil {
		t.Fatal("dir traversal should fail")
	}
	if _, err := ops.ZipTreePaths(d, sites.TreePublic, "", nil, ""); err == nil {
		t.Fatal("empty names should fail")
	}
	// Failed zips leave no staging files behind.
	entries, _ := os.ReadDir(filepath.Join(ops.UploadsRoot, d))
	for _, e := range entries {
		t.Fatalf("leftover staging file %s", e.Name())
	}
}
