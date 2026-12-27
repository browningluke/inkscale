// Package ui holds everything that talks to the terminal: lines that fit its
// width, progress bars, a y/N prompt and JSON output.
package ui

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"
	"github.com/schollz/progressbar/v3"
	"golang.org/x/term"
)

// ErrNoTTY is returned by Confirm when stdin/stdout isn't interactive.
var ErrNoTTY = errors.New("confirmation required but not running in a terminal (use -y)")

// Interactive reports whether we can prompt the user.
func Interactive() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// Confirm asks a y/N question on the terminal.
func Confirm(q string) (bool, error) {
	if !Interactive() {
		return false, ErrNoTTY
	}
	fmt.Print(q + " (y/N) ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	return strings.EqualFold(strings.TrimSpace(line), "y"), nil
}

// JSON writes v as indented JSON.
func JSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// Bytes formats n in decimal units: 2.6 MB.
func Bytes(n int64) string {
	const unit = 1000
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "kMGTPE"[exp])
}

// Width is stdout's terminal width, or 0 when stdout isn't a terminal (logs,
// pipes): then Line and PathLine never shorten anything.
func Width() int {
	w, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		return 0
	}
	return w
}

// Line is prefix+name+suffix, with only name shortened (its end replaced by
// "…") so the line fits the terminal. Put the fixed-width parts (status, sizes)
// in prefix and short notes in suffix; they are never cut.
func Line(prefix, name, suffix string) string {
	return fit(prefix, name, suffix, Width(), false)
}

// PathLine is Line for paths: it cuts the start of name ("…/Series/"), keeping
// the end, which is the part that tells chapters apart.
func PathLine(prefix, name, suffix string) string {
	return fit(prefix, name, suffix, Width(), true)
}

func fit(prefix, name, suffix string, width int, left bool) string {
	avail := width - runewidth.StringWidth(prefix) - runewidth.StringWidth(suffix)
	if width == 0 || runewidth.StringWidth(name) <= avail {
		return prefix + name + suffix
	}
	avail = max(avail, 1)
	if left {
		name = runewidth.TruncateLeft(name, runewidth.StringWidth(name)-avail+1, "…")
	} else {
		name = runewidth.Truncate(name, avail, "…")
	}
	return prefix + name + suffix
}

// Bar is a progress counter; a no-op when not on a TTY.
type Bar interface {
	Add(int) error
	Finish() error
}

type nopBar struct{}

func (nopBar) Add(int) error { return nil }
func (nopBar) Finish() error { return nil }

// Progress returns a bar of n steps on a TTY, or a no-op otherwise.
func Progress(n int, label string) Bar {
	if !term.IsTerminal(int(os.Stderr.Fd())) {
		return nopBar{}
	}
	w, _, _ := term.GetSize(int(os.Stderr.Fd()))
	return newBar(os.Stderr, n, label, w)
}

const (
	barWidth = 20
	// barRest is what a bar draws besides its label and bar:
	// " 100% |" + "| (1234/1234) [10m10s:59m59s]".
	barRest = 36
)

// newBar draws to out, with label shortened so the line fits width columns (0 = unknown).
func newBar(out io.Writer, n int, label string, width int) *progressbar.ProgressBar {
	if width > 0 {
		label = fit("", label, "", max(width-barWidth-barRest, 8), false)
	}
	return progressbar.NewOptions(n,
		progressbar.OptionSetWriter(out),
		progressbar.OptionSetDescription(label),
		progressbar.OptionSetWidth(barWidth),
		progressbar.OptionShowCount(),
		progressbar.OptionClearOnFinish(),
	)
}
