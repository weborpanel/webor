package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// One reader for all prompts: a second bufio.Reader on stdin would swallow
// input already buffered by the first.
var stdin = bufio.NewReader(os.Stdin)

func stdinIsTTY() bool {
	_, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS)
	return err == nil
}

func readLine() (string, bool) {
	line, err := stdin.ReadString('\n')
	if err != nil && (err != io.EOF || line == "") {
		return "", false
	}
	return strings.TrimSpace(line), true
}

func confirmTTY(prompt string) bool {
	if !stdinIsTTY() {
		return false
	}
	fmt.Fprint(os.Stderr, prompt+" [y/N] ")
	line, ok := readLine()
	if !ok {
		return false
	}
	line = strings.ToLower(line)
	return line == "y" || line == "yes"
}

// termSafe renders text that came from the panel (domains, file names, plan
// lines) as visible escapes when it contains control, bidi-override, or
// zero-width characters, so it cannot move the cursor, recolor, or hide part
// of an approval plan in root's terminal.
func termSafe(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
			fmt.Fprintf(&b, "\\x%02x", r)
		case r == 0x061c, r >= 0x200b && r <= 0x200f, r >= 0x2028 && r <= 0x202e,
			r >= 0x2066 && r <= 0x2069, r == 0xfeff:
			fmt.Fprintf(&b, "\\u%04x", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
