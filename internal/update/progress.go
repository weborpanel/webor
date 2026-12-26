package update

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Progress reports apply steps. A nil Progress is silent (helper, tests).
type Progress interface {
	Begin(total int)
	Step(message string)
	Download(written, total int64)
	Finish()
	Fail()
}

// Reporter writes numbered steps to w. On a TTY it also draws a spinner or
// download bar. JSON and other machine output should stay off this writer.
type Reporter struct {
	mu       sync.Mutex
	w        io.Writer
	anim     bool
	total    int
	current  int
	spinStop chan struct{}
	spinDone chan struct{}
	lastDraw time.Time
	barDrawn bool
}

// NewReporter writes progress to w (typically os.Stderr).
func NewReporter(w io.Writer) *Reporter {
	if w == nil {
		w = io.Discard
	}
	return &Reporter{w: w, anim: writerAnimates(w)}
}

// ApplyStepCount is the number of Apply steps for opt (migrate is separate).
func ApplyStepCount(opt ApplyOptions) int {
	if opt.DryRun {
		return 1
	}
	n := 6 // check, tarball, sums, verify, extract, binaries
	if !opt.SkipUnits {
		n++
	}
	if !opt.SkipRestart {
		n++
	}
	return n
}

func writerAnimates(w io.Writer) bool {
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}

func progressBegin(p Progress, total int) {
	if p != nil {
		p.Begin(total)
	}
}

func progressStep(p Progress, message string) {
	if p != nil {
		p.Step(message)
	}
}

func progressFail(p Progress) {
	if p != nil {
		p.Fail()
	}
}

func (r *Reporter) Begin(total int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.total == 0 && total > 0 {
		r.total = total
	}
}

func (r *Reporter) Step(message string) {
	r.mu.Lock()
	r.stopSpinLocked()
	r.clearBarLocked()
	r.current++
	total := r.total
	if total <= 0 {
		total = r.current
	}
	fmt.Fprintf(r.w, "[%d/%d] %s\n", r.current, total, message)
	if r.anim {
		r.startSpinLocked(message)
	}
	r.mu.Unlock()
}

func (r *Reporter) Download(written, total int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.anim {
		return
	}
	now := time.Now()
	if written < total && !r.lastDraw.IsZero() && now.Sub(r.lastDraw) < 80*time.Millisecond {
		return
	}
	r.lastDraw = now
	r.stopSpinLocked()
	line := formatDownloadBar(written, total)
	fmt.Fprintf(r.w, "\r      %s", line)
	r.barDrawn = true
	if total > 0 && written >= total {
		fmt.Fprint(r.w, "\n")
		r.barDrawn = false
	}
}

func (r *Reporter) Finish() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopSpinLocked()
	r.clearBarLocked()
}

func (r *Reporter) Fail() {
	r.Finish()
}

func (r *Reporter) startSpinLocked(message string) {
	r.stopSpinLocked()
	stop := make(chan struct{})
	done := make(chan struct{})
	r.spinStop = stop
	r.spinDone = done
	go func() {
		defer close(done)
		frames := []byte{'|', '/', '-', '\\'}
		i := 0
		t := time.NewTicker(100 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				r.mu.Lock()
				if r.spinStop != stop {
					r.mu.Unlock()
					return
				}
				fmt.Fprintf(r.w, "\r      %c %s", frames[i%len(frames)], message)
				i++
				r.mu.Unlock()
			}
		}
	}()
}

func (r *Reporter) stopSpinLocked() {
	if r.spinStop == nil {
		return
	}
	close(r.spinStop)
	done := r.spinDone
	r.spinStop = nil
	r.spinDone = nil
	r.mu.Unlock()
	<-done
	r.mu.Lock()
	if r.anim {
		fmt.Fprint(r.w, "\r\033[K")
	}
}

func (r *Reporter) clearBarLocked() {
	if !r.barDrawn {
		return
	}
	if r.anim {
		fmt.Fprint(r.w, "\r\033[K")
	} else {
		fmt.Fprint(r.w, "\n")
	}
	r.barDrawn = false
}

func formatDownloadBar(written, total int64) string {
	if total <= 0 {
		return fmt.Sprintf("%s downloaded", formatBytes(written))
	}
	if written > total {
		written = total
	}
	pct := int(written * 100 / total)
	width := 20
	filled := width * pct / 100
	if filled > width {
		filled = width
	}
	bar := strings.Repeat("=", filled)
	if filled < width {
		bar += ">"
		bar += strings.Repeat(" ", width-filled-1)
	}
	return fmt.Sprintf("[%-20s] %3d%%  %s/%s", bar, pct, formatBytes(written), formatBytes(total))
}

func formatBytes(n int64) string {
	if n < 0 {
		return "?"
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
}

// FormatDownloadBar is exported for tests.
func FormatDownloadBar(written, total int64) string {
	return formatDownloadBar(written, total)
}
