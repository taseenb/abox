package life

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// What the upgrade shows: one line per phase (u.step), the rows of the preflight a user acts on, the target release's
// installer's own step lines, a summary; everything else is the details, and the log keeps it all.

// step runs fn as one phase of the upgrade (runStep); with Progress, its line goes to the log too. The first phase that
// fails keeps its details for the failure (failureDetails).
func (u *Upgrade) step(words string, fn func() (ok bool, said string)) bool {
	u.phase.Reset()
	ok, said := runStep(u.Progress, u.out(), words, fn)
	if !ok && !u.hasFault {
		u.hasFault, u.failure = true, u.phase.Bytes()
	}
	if said != "" && u.Progress != nil && u.log != nil {
		_, _ = io.WriteString(u.log, markOf(ok)+" "+said+"\n")
	}
	return ok
}

// runStep runs fn as one step of p: a spinner with words while it runs, then fn's line, ✓ or ✗; fn's words "" end a
// wait that leaves no line. Without p the line is written to out.
func runStep(p StepProgress, out io.Writer, words string, fn func() (ok bool, said string)) (bool, string) {
	end := func(bool, string) {}
	if p != nil {
		end = p.Start(words)
	}
	ok, said := fn()
	end(ok, said)
	if p == nil && said != "" {
		_, _ = io.WriteString(out, markOf(ok)+" "+said+"\n")
	}
	return ok, said
}

func markOf(ok bool) string {
	if ok {
		return "✓"
	}
	return "✗"
}

var preflightTally = regexp.MustCompile(`(?m)^preflight: (\d+) ok, (\d+) planned, (\d+) warning\(s\), (\d+) failure\(s\)$`)

// tally is the preflight's counts in words, the zero ones left out but ok: "17 ok, 2 planned"; "" when its report has
// none.
func tally(report string) string {
	m := preflightTally.FindStringSubmatch(report)
	if m == nil {
		return ""
	}
	words := []string{m[1] + " ok"}
	for i, word := range []string{"planned", "warning", "failure"} {
		switch n := m[i+2]; {
		case n == "0":
		case word == "planned" || n == "1":
			words = append(words, n+" "+word)
		default:
			words = append(words, n+" "+word+"s")
		}
	}
	return strings.Join(words, ", ")
}

// rows are the preflight report's rows a user acts on: its warnings and failures, and with plan what it would do.
func rows(report string, plan bool) []string {
	kinds := []string{"[warn]", "[fail]"}
	if plan {
		kinds = append(kinds, "[plan]")
	}
	var out []string
	for _, line := range strings.Split(report, "\n") {
		if kind, _, _ := strings.Cut(strings.TrimSpace(line), " "); slices.Contains(kinds, kind) {
			out = append(out, line)
		}
	}
	return out
}

// preflight runs the target release's read-only preflight as the step "Preflight · 17 ok, 2 planned": its whole report
// goes to the details, its warning and failing rows (and with dry what it would do) stay visible, then its complaints.
// The report is the installer's whole output (--verbose), whose rows and counts are the same in every release.
func (u *Upgrade) preflight(env []string, source string, dry bool) bool {
	var report, complaints bytes.Buffer
	ok := u.step("Preflight", func() (bool, string) {
		ok := u.child(env, source, "--check", true, &report, &complaints)
		_, _ = sys.DetailsOf(u.out()).Write(report.Bytes())
		words := "Preflight"
		if t := tally(report.String()); t != "" {
			words += " · " + t
		}
		return ok, words
	})
	if !u.Verbose { // shown whole already
		for _, row := range rows(report.String(), dry) {
			fmt.Fprintln(u.out(), row)
		}
	}
	_, _ = u.errw().Write(complaints.Bytes())
	return ok
}

// stepLines splits the target release's installer's standard output, line by line: its step lines (✓ ! ✗) are shown,
// every other line (its summary, and its whole log with --verbose) goes to the details. Its own preflight line goes
// there too: the upgrade said its preflight a moment before.
type stepLines struct {
	shown, details io.Writer
	buf            []byte
}

func (w *stepLines) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		w.line(w.buf[:i+1])
		w.buf = w.buf[i+1:]
	}
}

// Flush writes a last line with no newline.
func (w *stepLines) Flush() {
	if len(w.buf) > 0 {
		w.line(append(w.buf, '\n'))
		w.buf = nil
	}
}

func (w *stepLines) line(l []byte) {
	s := string(l)
	step := strings.HasPrefix(s, "✓ ") || strings.HasPrefix(s, "! ") || strings.HasPrefix(s, "✗ ")
	if step && !strings.HasPrefix(s, "✓ Preflight") {
		_, _ = w.shown.Write(l)
		return
	}
	_, _ = w.details.Write(l)
}

// failed says what a failed upgrade left, visibly: the rollback's result, the snapshot, the failed phase's last lines,
// the log and the next command; when the rollback did not complete, what to put back by hand.
func (u *Upgrade) failed(dir, logName, from string, undone bool) {
	w := u.errw()
	if undone {
		fmt.Fprintf(w, "The upgrade failed. abox %s is back as it was. Snapshot: %s\n", from, dir)
	} else {
		fmt.Fprintf(w, "The upgrade failed, and the rollback did not finish. Stop the abox units, then copy back these folders:\n")
		fmt.Fprintf(w, "  tree:  %s/tree  -> %s\n", dir, u.P.Tree)
		fmt.Fprintf(w, "  etc:   %s/etc   -> %s\n", dir, u.P.Etc)
		fmt.Fprintf(w, "  units: %s/units -> %s\n", dir, u.P.Systemd)
		if dirIn(u.S.FS, dir+"/ext") {
			fmt.Fprintf(w, "  ext:   %s/ext   -> %s\n", dir, box.OutsideCatalog(u.P))
		}
	}
	u.failureDetails(logName)
	fmt.Fprintln(w, "Next: sudo abox doctor")
}

// teeWriter writes to a, then to the log b; one write at a time for every tee of the same log (mu), the writers are
// concurrent. Neither side failing stops the other.
type teeWriter struct {
	mu   *sync.Mutex
	a, b io.Writer
}

func (t *teeWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, _ = t.a.Write(p)
	_, _ = t.b.Write(p)
	return len(p), nil
}
