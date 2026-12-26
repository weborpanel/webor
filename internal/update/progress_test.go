package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReporterNonTTYSteps(t *testing.T) {
	var buf bytes.Buffer
	r := NewReporter(&buf)
	if r.anim {
		t.Fatal("buffer writer should not animate")
	}
	r.Begin(2)
	r.Step("Checking channel beta")
	r.Download(50, 100) // ignored off TTY
	r.Step("Verifying checksum")
	r.Finish()
	got := buf.String()
	want := "[1/2] Checking channel beta\n[2/2] Verifying checksum\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestFormatDownloadBar(t *testing.T) {
	got := FormatDownloadBar(0, 0)
	if !strings.Contains(got, "downloaded") {
		t.Fatalf("unknown size: %q", got)
	}
	got = FormatDownloadBar(5*1024*1024, 10*1024*1024)
	if !strings.Contains(got, "50%") {
		t.Fatalf("percent: %q", got)
	}
	if !strings.Contains(got, "5.0 MiB/10.0 MiB") {
		t.Fatalf("bytes: %q", got)
	}
	got = FormatDownloadBar(10*1024*1024, 10*1024*1024)
	if !strings.Contains(got, "100%") {
		t.Fatalf("complete: %q", got)
	}
}

func TestReporterAnimSpinnerStops(t *testing.T) {
	var buf bytes.Buffer
	r := NewReporter(&buf)
	r.anim = true
	r.Begin(1)
	r.Step("Working")
	time.Sleep(150 * time.Millisecond)
	r.Download(3, 10)
	r.Finish()
	if buf.Len() == 0 {
		t.Fatal("expected spinner or bar output")
	}
}

type recProgress struct {
	steps     []string
	downloads int
	failed    bool
}

func (p *recProgress) Begin(int)             {}
func (p *recProgress) Step(message string)   { p.steps = append(p.steps, message) }
func (p *recProgress) Download(int64, int64) { p.downloads++ }
func (p *recProgress) Finish()               {}
func (p *recProgress) Fail()                 { p.failed = true }

func TestApplyNilProgressStillWorks(t *testing.T) {
	latest := "0.2.0"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/VERSION") {
			_, _ = io.WriteString(w, latest+"\n")
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	res, err := Apply(context.Background(), ApplyOptions{
		BaseURL: srv.URL,
		Channel: "beta",
		Current: "0.1.0",
		DryRun:  true,
		BinDir:  t.TempDir(),
		Client:  srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.To != latest || !res.DryRun {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestApplyReportsSteps(t *testing.T) {
	latest := "0.2.0"
	tarName := "webor-linux-amd64.tar.gz"
	tarPath := filepath.Join(t.TempDir(), tarName)
	if err := writeMiniReleaseTar(tarPath); err != nil {
		t.Fatal(err)
	}
	tarBytes, err := os.ReadFile(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(tarBytes)
	sums := hex.EncodeToString(sum[:]) + "  " + tarName + "\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/VERSION"):
			_, _ = io.WriteString(w, latest+"\n")
		case strings.HasSuffix(r.URL.Path, "/"+tarName):
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(tarBytes)))
			_, _ = w.Write(tarBytes)
		case strings.HasSuffix(r.URL.Path, "/SHA256SUMS"):
			_, _ = io.WriteString(w, sums)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	rec := &recProgress{}
	binDir := t.TempDir()
	res, err := Apply(context.Background(), ApplyOptions{
		BaseURL:      srv.URL,
		Channel:      "beta",
		Current:      "0.1.0",
		BinDir:       binDir,
		UnitDir:      t.TempDir(),
		SkipUnits:    true,
		SkipRestart:  true,
		Client:       srv.Client(),
		Progress:     rec,
		PanelEnvPath: filepath.Join(t.TempDir(), "panel.env"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.To != latest {
		t.Fatalf("to=%s", res.To)
	}
	if rec.failed {
		t.Fatal("progress Fail on success")
	}
	if rec.downloads == 0 {
		t.Fatal("expected download progress events")
	}
	want := []string{
		"Checking channel beta",
		"Downloading " + tarName,
		"Downloading SHA256SUMS",
		"Verifying checksum",
		"Extracting release",
		"Installing binaries",
	}
	if strings.Join(rec.steps, "|") != strings.Join(want, "|") {
		t.Fatalf("steps=%v want %v", rec.steps, want)
	}
	if _, err := os.Stat(filepath.Join(binDir, "webor")); err != nil {
		t.Fatal(err)
	}
}

func TestApplyStepCount(t *testing.T) {
	if n := ApplyStepCount(ApplyOptions{DryRun: true}); n != 1 {
		t.Fatalf("dry-run steps=%d", n)
	}
	if n := ApplyStepCount(ApplyOptions{}); n != 8 {
		t.Fatalf("full apply steps=%d", n)
	}
	if n := ApplyStepCount(ApplyOptions{SkipUnits: true, SkipRestart: true}); n != 6 {
		t.Fatalf("skip units/restart steps=%d", n)
	}
}
