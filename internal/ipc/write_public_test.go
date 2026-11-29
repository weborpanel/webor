package ipc

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestWritePublicFileBinarySurvivesJSON(t *testing.T) {
	// Non-UTF-8 bytes that JSON would corrupt if sent as a Go string field.
	raw := []byte{0x50, 0x4b, 0x03, 0x04, 0xff, 0xfe, 0x00, 0x80, 0x7f}
	args := WritePublicFileArgs{
		Domain:        "example.com",
		Path:          "bin.zip",
		ContentBase64: base64.StdEncoding.EncodeToString(raw),
	}
	enc, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	var got WritePublicFileArgs
	if err := json.Unmarshal(enc, &got); err != nil {
		t.Fatal(err)
	}
	data, err := decodeWritePublicContent(got)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, raw) {
		t.Fatalf("binary corrupted via JSON: got %x want %x", data, raw)
	}
}

func TestWritePublicFileLegacyUTF8Content(t *testing.T) {
	args := WritePublicFileArgs{Domain: "example.com", Path: "a.txt", Content: "hello"}
	data, err := decodeWritePublicContent(args)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello" {
		t.Fatalf("got %q", data)
	}
}

func TestWritePublicFileStringContentCorruptsBinary(t *testing.T) {
	// Documents why content_base64 is required: JSON string transport replaces
	// invalid UTF-8 with U+FFFD.
	raw := []byte{0xff, 0xfe, 0x00, 0x80}
	enc, err := json.Marshal(WritePublicFileArgs{
		Domain:  "example.com",
		Path:    "x.bin",
		Content: string(raw),
	})
	if err != nil {
		t.Fatal(err)
	}
	var got WritePublicFileArgs
	if err := json.Unmarshal(enc, &got); err != nil {
		t.Fatal(err)
	}
	data, err := decodeWritePublicContent(got)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(data, raw) {
		t.Fatal("expected legacy Content path to corrupt non-UTF-8 (test assumption changed)")
	}
	if !bytes.Contains(data, []byte{0xef, 0xbf, 0xbd}) {
		t.Fatalf("expected UTF-8 replacement bytes, got %x", data)
	}
}
