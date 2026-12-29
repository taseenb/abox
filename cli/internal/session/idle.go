package session

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The person's server stops once no session has been attached to it for IdleWindow (fixed, not a
// setting). EnsureServer writes the attached mark (root's, beside the password: the time a session last opened) and
// starts, with the server, a transient timer; every IdleTick the timer runs the hidden `abox session idle --harness ID`
// (Idle), which writes the mark again while a session is attached, and stops the server and the timer once the mark is
// IdleWindow old. The next session starts the server again.

const (
	// IdleWindow is how long the person's server runs with no session attached.
	IdleWindow = 60 * time.Minute
	// IdleTick is how often the timer looks.
	IdleTick = 5 * time.Minute
)

// AttachedMark is harness id's mark: the Unix time a session of it was last seen open (root's, 0600, in the password's
// folder, made again at each boot).
func AttachedMark(p box.Paths, id string) string {
	return filepath.Join(box.DevPasswordDir(p, id), "attached")
}

// IdleTimer is the timer's unit name (its service's too), under the person's prefix: the way down's stop of abox-dev-*
// stops it with the server.
func IdleTimer(id string) string { return box.DevUnitPrefix + id + "-idle" }

// markAttached writes now in harness id's mark.
func markAttached(f sys.FS, p box.Paths, id string, now time.Time) error {
	return f.WriteFile(AttachedMark(p, id), []byte(strconv.FormatInt(now.Unix(), 10)+"\n"), 0o600)
}

// lastAttached is the mark's time; false when it is missing or holds no time.
func lastAttached(f sys.FS, p box.Paths, id string) (time.Time, bool) {
	data, err := f.ReadFileLimit(AttachedMark(p, id), 64)
	if err != nil {
		return time.Time{}, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(n, 0), true
}

// ensureIdleTimer starts harness id's timer when it does not run. One that cannot start costs the session nothing: the
// person is told the server will not stop by itself.
func ensureIdleTimer(ctx context.Context, d Deps, s ServerSpec) {
	if active, _ := serverState(ctx, d.Run, IdleTimer(s.ID)+".timer"); active {
		return
	}
	res, err := d.Run.Run(ctx, sys.Cmd{Name: "systemd-run", Args: idleTimerArgv(s.Paths, s.ID)})
	if (err != nil || res.ExitCode != 0) && d.Warn != nil {
		d.Warn("the %s server will not stop by itself when no session is open: %s did not start (%s)", s.Name,
			IdleTimer(s.ID)+".timer", failure(res, err))
	}
}

// idleTimerArgv is systemd-run's arguments for harness id's timer: as root, every IdleTick from its start.
func idleTimerArgv(p box.Paths, id string) []string {
	tick := strconv.Itoa(int(IdleTick.Minutes())) + "min"
	return []string{"--unit=" + IdleTimer(id), "--on-active=" + tick, "--on-unit-active=" + tick, "--collect", "--quiet",
		"--description=abox: stop the person's " + id + " server once no session is open",
		"--", filepath.Join(p.Tree, "bin", "abox"), "session", "idle", "--harness", id}
}

// IdleState is what one tick of the timer found.
type IdleState int

const (
	// IdleGone: the server does not run; the timer is stopped.
	IdleGone IdleState = iota
	// IdleAttached: a session is attached; the mark is written again.
	IdleAttached
	// IdleKept: none attached, the last one under IdleWindow ago.
	IdleKept
	// IdleStopped: none attached for IdleWindow; the server and the timer are stopped.
	IdleStopped
)

// Idle is one tick of harness id's timer: the server not running stops the timer; a session attached writes the mark
// again; none attached with the mark IdleWindow old (looked at again just before, should a session have opened) stops
// the server and the timer. No mark, or one in the future (the clock set back), starts the window now. It returns the
// time since the last session.
func Idle(ctx context.Context, d Deps, p box.Paths, id string) (IdleState, time.Duration, error) {
	unit, timer := box.DevServerUnit(id), IdleTimer(id)+".timer"
	if active, _ := serverState(ctx, d.Run, unit); !active {
		return IdleGone, 0, stop(ctx, d.Run, timer)
	}
	now := d.Now()
	if Attached(ctx, d.Run, id) {
		return IdleAttached, 0, markAttached(d.FS, p, id, now)
	}
	last, ok := lastAttached(d.FS, p, id)
	if !ok || last.After(now) {
		return IdleKept, 0, markAttached(d.FS, p, id, now)
	}
	if now.Sub(last) < IdleWindow {
		return IdleKept, now.Sub(last), nil
	}
	if again, _ := lastAttached(d.FS, p, id); again.After(last) || Attached(ctx, d.Run, id) {
		return IdleKept, 0, nil
	}
	return IdleStopped, now.Sub(last), stop(ctx, d.Run, unit, timer)
}

// IdleLine is the tick's line in the journal.
func IdleLine(id string, st IdleState, since time.Duration) string {
	unit := box.DevServerUnit(id)
	switch st {
	case IdleGone:
		return unit + " does not run: " + IdleTimer(id) + ".timer stopped"
	case IdleAttached:
		return unit + ": a session is open"
	case IdleStopped:
		return fmt.Sprintf("%s stopped: no session open for %d minutes", unit, int(since.Minutes()))
	}
	return fmt.Sprintf("%s: no session open for %d minutes; it stops after %d", unit, int(since.Minutes()),
		int(IdleWindow.Minutes()))
}

// stop stops units.
func stop(ctx context.Context, run sys.Runner, units ...string) error {
	res, err := run.Run(ctx, sys.Cmd{Name: "systemctl", Args: append([]string{"stop"}, units...)})
	if err != nil || res.ExitCode != 0 {
		return fmt.Errorf("could not stop %s: %s", strings.Join(units, " "), failure(res, err))
	}
	return nil
}
