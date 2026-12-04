package ipc

import (
	"strings"
	"testing"
)

func TestValidateTrashTreePathsArgs(t *testing.T) {
	ok := TrashTreePathsArgs{Domain: "example.com", Tree: "public", Paths: []string{"a.txt", "dir/b.txt"}}
	if err := ValidateTrashTreePathsArgs(ok); err != nil {
		t.Fatal(err)
	}
	cases := map[string]TrashTreePathsArgs{
		"logs tree":  {Domain: "example.com", Tree: "logs", Paths: []string{"a"}},
		"bad tree":   {Domain: "example.com", Tree: "data", Paths: []string{"a"}},
		"bad domain": {Domain: "../x", Tree: "public", Paths: []string{"a"}},
		"no paths":   {Domain: "example.com", Tree: "public"},
		"traversal":  {Domain: "example.com", Tree: "public", Paths: []string{"../etc/passwd"}},
		"absolute":   {Domain: "example.com", Tree: "public", Paths: []string{"/etc/passwd"}},
		"empty path": {Domain: "example.com", Tree: "public", Paths: []string{""}},
		"too many":   {Domain: "example.com", Tree: "public", Paths: make([]string, 1001)},
	}
	for name, a := range cases {
		if err := ValidateTrashTreePathsArgs(a); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestValidateTrashIDsArgs(t *testing.T) {
	id := strings.Repeat("a1", 16)
	if err := ValidateTrashIDsArgs(TrashIDsArgs{Domain: "example.com", IDs: []string{id}}); err != nil {
		t.Fatal(err)
	}
	for name, a := range map[string]TrashIDsArgs{
		"no ids":    {Domain: "example.com"},
		"short id":  {Domain: "example.com", IDs: []string{"abc"}},
		"traversal": {Domain: "example.com", IDs: []string{"../" + id[:29]}},
		"upper":     {Domain: "example.com", IDs: []string{strings.ToUpper(id)}},
		"domain":    {Domain: "", IDs: []string{id}},
	} {
		if err := ValidateTrashIDsArgs(a); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if err := ValidateListTrashArgs(ListTrashArgs{Domain: "bad domain"}); err == nil {
		t.Error("expected domain error")
	}
}

func TestValidateZipTreePathsArgs(t *testing.T) {
	if err := ValidateZipTreePathsArgs(ZipTreePathsArgs{Domain: "example.com", Tree: "logs", Dir: "", Names: []string{"a.log"}}); err != nil {
		t.Fatalf("zip of logs should be allowed: %v", err)
	}
	if err := ValidateZipTreePathsArgs(ZipTreePathsArgs{Domain: "example.com", Dir: "sub", Names: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	for name, a := range map[string]ZipTreePathsArgs{
		"no names":      {Domain: "example.com"},
		"slash name":    {Domain: "example.com", Names: []string{"a/b"}},
		"dotdot name":   {Domain: "example.com", Names: []string{".."}},
		"backslash":     {Domain: "example.com", Names: []string{`a\b`}},
		"dir traversal": {Domain: "example.com", Dir: "../x", Names: []string{"a"}},
		"bad tree":      {Domain: "example.com", Tree: "data", Names: []string{"a"}},
	} {
		if err := ValidateZipTreePathsArgs(a); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
