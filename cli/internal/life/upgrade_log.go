package life

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The upgrade's log, and what a failure shows of its details: the failed phase's last lines and where the log is.

// startLog opens the upgrade's log (latest.log points at it); from then on it gets every line the upgrade writes.
func (u *Upgrade) startLog() (io.WriteCloser, string, error) {
	if err := u.ensureRootDir(u.P.LogDir, 0o755); err != nil {
		return nil, "", err
	}
	name := filepath.Join(u.P.LogDir, "upgrade-"+u.now().Format("20060102T150405Z")+".log")
	f, err := u.S.FS.CreateWriter(name, 0o640)
	if err != nil {
		return nil, "", fmt.Errorf("could not create the upgrade log %s: %w", name, err)
	}
	if !u.Test {
		if gid, ok := sys.LookupGroupID(u.Ctx, u.S.Runner, apply.LogGroup(u.Ctx, u.S)); ok {
			if n, err := strconv.Atoi(gid); err == nil {
				_ = u.S.FS.Lchown(name, 0, n)
			}
		}
	}
	u.linkLatest(name)
	// the log gets all: what is shown, the details (shown with -v, else held), the warnings, each phase's line
	mu, shown := &sync.Mutex{}, u.S.Out
	u.Out = u.watched(sys.Detailed(&teeWriter{mu: mu, a: shown, b: f}, &teeWriter{mu: mu, a: sys.DetailsOf(shown), b: f}))
	u.Err = &teeWriter{mu: mu, a: u.S.Err, b: f}
	u.log = &teeWriter{mu: mu, a: io.Discard, b: f}
	u.info("log: %s", name)
	return f, name, nil
}

// linkLatest points latest.log at name, the newest log (`abox logs` shows it); a directory there gets the link inside.
func (u *Upgrade) linkLatest(name string) {
	if name == "" {
		return
	}
	latest := filepath.Join(u.P.LogDir, "latest.log")
	if info, err := u.S.FS.Lstat(latest); err == nil && info.IsDir() {
		latest = filepath.Join(latest, filepath.Base(name))
	}
	if info, err := u.S.FS.Lstat(latest); err == nil && !info.IsDir() || err == nil && info.Mode()&fs.ModeSymlink != 0 {
		_ = u.S.FS.Remove(latest)
	}
	_ = u.S.FS.Symlink(name, latest)
}

// watched is w whose details also go to the running phase's (u.phase, which step empties as a phase starts): a failure
// shows the failed phase's last lines.
func (u *Upgrade) watched(w io.Writer) io.Writer {
	return sys.Detailed(w, &teeWriter{mu: &sync.Mutex{}, a: sys.DetailsOf(w), b: &u.phase})
}

// failureLines: how many of the failed phase's detail lines a failure shows; the log keeps them all.
const failureLines = 10

// failureDetails says what of the details matters to a failure: the failed phase's last lines when the details were
// held (held), then the log, which sudo abox logs shows (logName "": none yet).
func (u *Upgrade) failureDetails(logName string) {
	w := u.errw()
	if lines, before := lastLines(u.failure, failureLines); u.held() && len(lines) > 0 {
		if before == 0 {
			fmt.Fprintln(w, "Details:")
		} else {
			fmt.Fprintf(w, "Details (the last %d of %d lines):\n", len(lines), before+len(lines))
		}
		fmt.Fprintln(w, strings.Join(lines, "\n"))
	}
	if logName != "" {
		fmt.Fprintf(w, "Full log: sudo abox logs (%s)\n", logName)
	}
}

// held: the details were held, not shown as they came (with -v, or without Progress: each line on the output).
func (u *Upgrade) held() bool { return u.Progress != nil && !u.Verbose }

// lastLines: text's last n lines, the blank lines at its ends left out, and how many lines came before them.
func lastLines(text []byte, n int) (lines []string, before int) {
	s := strings.Trim(string(text), "\n")
	if strings.TrimSpace(s) == "" {
		return nil, 0
	}
	lines = strings.Split(s, "\n")
	if len(lines) <= n {
		return lines, 0
	}
	return lines[len(lines)-n:], len(lines) - n
}

// guardSignals: until the returned function is called, SIGINT, SIGTERM and SIGHUP do not stop this process, and
// SIGPIPE does not kill it. All are handled, never ignored: an ignored signal is inherited by the children across
// exec, a handled one is reset there.
func guardSignals(w io.Writer) (stop func()) {
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-signals:
				if s != syscall.SIGPIPE {
					fmt.Fprintf(w, "abox: warning: received %v. The upgrade continues, and a failure is rolled back.\n", s)
				}
			case <-done:
				return
			}
		}
	}()
	return func() {
		signal.Stop(signals)
		close(done)
	}
}
