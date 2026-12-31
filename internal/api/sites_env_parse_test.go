package api

import (
	"strings"
	"testing"
)

func TestParseEnvPasteDialect(t *testing.T) {
	got, err := parseEnvPaste(`
# comment
export FOO=bar
BAZ="quoted value"
QUX='single'
FOO=updated
SPACED =  hello world  
`)
	if err != nil {
		t.Fatal(err)
	}
	want := []envPasteEntry{
		{Key: "FOO", Value: "updated"},
		{Key: "BAZ", Value: "quoted value"},
		{Key: "QUX", Value: "single"},
		{Key: "SPACED", Value: "hello world"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entry %d: got %+v want %+v", i, got[i], want[i])
		}
	}
}

func TestParseEnvPasteRejects(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"empty", "\n# only comments\n", "paste has no variables"},
		{"invalid key", "1FOO=bar", "line 1: invalid env key"},
		{"empty value", "FOO=", "line 1: value is required"},
		{"unclosed", `FOO="bar`, "line 1: unclosed quote"},
		{"injected", "PORT=8080", "line 1: PORT is injected by Webor"},
		{"no equals", "FOO", "line 1: expected KEY=value"},
		{"quoted empty", `FOO=""`, "line 1: value is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseEnvPaste(tc.in)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err=%v want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "bar") || strings.Contains(err.Error(), "8080") {
				t.Fatalf("error leaked a value: %v", err)
			}
		})
	}
}

func TestParseEnvPasteTooLarge(t *testing.T) {
	_, err := parseEnvPaste("FOO=" + strings.Repeat("a", envPasteMaxBytes))
	if err == nil || err.Error() != "paste is larger than 64 KiB" {
		t.Fatalf("err=%v", err)
	}
}
