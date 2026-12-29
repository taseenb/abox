package session

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

const openTUI = "abox-dev-session-opencode-1a2b3c4d.service loaded active running OpenCode\n"

// states: `systemctl show`'s answer per unit, the last argument: active when listed, else inactive.
func states(active ...string) func(sys.Cmd) sys.Result {
	return func(c sys.Cmd) sys.Result {
		st := "inactive"
		if slices.Contains(active, c.Args[len(c.Args)-1]) {
			st = "active"
		}
		return sys.Result{Stdout: []byte(state(st, 1000))}
	}
}

func writeMark(t *testing.T, p box.Paths, at time.Time) {
	t.Helper()
	if err := os.MkdirAll(box.DevPasswordDir(p, "opencode"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(AttachedMark(p, "opencode"), []byte(strconv.FormatInt(at.Unix(), 10)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readMark(t *testing.T, p box.Paths) string {
	t.Helper()
	data, err := os.ReadFile(AttachedMark(p, "opencode"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

// A session writes the attached mark and starts the idle timer with the server; a timer that runs is left
// alone, and one that cannot start costs the session only a warning.
func TestASessionStartsTheIdleTimerAndWritesTheMark(t *testing.T) {
	root := t.TempDir()
	s := spec(root)
	now := time.Unix(5000, 0)
	r := &systest.FakeRunner{}
	r.On("systemctl", "show").Responds(states())
	r.On("systemd-run").Exits(0)
	if _, err := EnsureServer(context.Background(), deps(r, &clock{now}, listening), s); err != nil {
		t.Fatal(err)
	}
	var timer []string
	for _, c := range r.Recorded() {
		if c.Cmd.Name == "systemd-run" && c.Cmd.Args[0] == "--unit=abox-dev-opencode-idle" {
			timer = c.Cmd.Args
		}
	}
	want := []string{"--unit=abox-dev-opencode-idle", "--on-active=5min", "--on-unit-active=5min", "--collect", "--quiet",
		"--description=abox: stop the person's opencode server once no session is open",
		"--", "/opt/abox/bin/abox", "session", "idle", "--harness", "opencode"}
	if !slices.Equal(timer, want) {
		t.Errorf("the timer:\n got %q\nwant %q", timer, want)
	}
	if got := readMark(t, s.Paths); got != "5000" {
		t.Errorf("mark = %q, want the session's time", got)
	}
	if info, err := os.Stat(AttachedMark(s.Paths, "opencode")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mark: %v %v", info, err)
	}

	// the server and its timer run: no start, the mark written again
	r = &systest.FakeRunner{}
	r.On("systemctl", "show").Responds(states(box.DevServerUnit("opencode"), "abox-dev-opencode-idle.timer"))
	if _, err := EnsureServer(context.Background(), deps(r, &clock{now.Add(time.Hour)}, listening), s); err != nil {
		t.Fatal(err)
	}
	if calls := strings.Join(r.Calls(), "\n"); strings.Contains(calls, "systemd-run") {
		t.Errorf("a running timer was started again:\n%s", calls)
	}
	if got := readMark(t, s.Paths); got != "8600" {
		t.Errorf("mark = %q, want the second session's time", got)
	}

	// the server runs, its timer does not and will not start: a warning, the session opens
	r = &systest.FakeRunner{}
	r.On("systemctl", "show").Responds(states(box.DevServerUnit("opencode")))
	r.On("systemd-run").Complains("Failed to start transient timer unit: Access denied").Exits(1)
	var warned []string
	d := deps(r, &clock{now}, listening)
	d.Warn = func(format string, a ...any) { warned = append(warned, format) }
	if _, err := EnsureServer(context.Background(), d, s); err != nil {
		t.Fatalf("a timer that did not start failed the session: %v", err)
	}
	if len(warned) != 1 || !strings.Contains(warned[0], "will not stop by itself") {
		t.Errorf("warned %q", warned)
	}
}

// One tick: what the timer does for each state of the server and its sessions.
func TestTheIdleTickStopsTheServerAnHourAfterTheLastSession(t *testing.T) {
	now := time.Unix(100000, 0)
	server, timer := box.DevServerUnit("opencode"), "abox-dev-opencode-idle.timer"
	for _, c := range []struct {
		name     string
		running  bool
		attached string
		mark     time.Duration // the mark's age; -1: no mark
		want     IdleState
		stop     string // the stop call; "": none
		markNow  bool   // the mark holds now after the tick
	}{
		{"the server does not run", false, "", 2 * time.Hour, IdleGone, "systemctl stop " + timer, false},
		{"a session is open", true, openTUI, 3 * time.Hour, IdleAttached, "", true},
		{"none open for 59 minutes", true, "", 59 * time.Minute, IdleKept, "", false},
		{"none open for an hour", true, "", time.Hour, IdleStopped, "systemctl stop " + server + " " + timer, false},
		{"no mark", true, "", -1, IdleKept, "", true},
		{"a mark in the future", true, "", -2 * time.Hour, IdleKept, "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := box.Paths{Root: t.TempDir(), Tree: "/opt/abox"}
			if err := os.MkdirAll(box.DevPasswordDir(p, "opencode"), 0o700); err != nil {
				t.Fatal(err)
			}
			if c.mark != -1 {
				writeMark(t, p, now.Add(-c.mark))
			}
			r := &systest.FakeRunner{}
			if c.running {
				r.On("systemctl", "show").Responds(states(server))
			} else {
				r.On("systemctl", "show").Responds(states())
			}
			r.On("systemctl", "list-units").Prints(c.attached)
			r.On("systemctl", "stop").Exits(0)
			st, _, err := Idle(context.Background(), Deps{FS: sys.OSFS{}, Run: r, Now: func() time.Time { return now }}, p, "opencode")
			if err != nil || st != c.want {
				t.Fatalf("state %d, want %d (%v)", st, c.want, err)
			}
			var stops []string
			for _, call := range r.Calls() {
				if strings.HasPrefix(call, "systemctl stop") {
					stops = append(stops, call)
				}
			}
			if got := strings.Join(stops, "\n"); got != c.stop {
				t.Errorf("stops %q, want %q", got, c.stop)
			}
			if c.markNow {
				if got := readMark(t, p); got != "100000" {
					t.Errorf("mark = %q, want now", got)
				}
			}
		})
	}
}

// A session that opens while the tick decides keeps the server: the tick looks again just before it stops it.
func TestTheIdleTickLooksAgainBeforeItStops(t *testing.T) {
	now := time.Unix(100000, 0)
	p := box.Paths{Root: t.TempDir(), Tree: "/opt/abox"}
	writeMark(t, p, now.Add(-2*time.Hour))
	r := &systest.FakeRunner{}
	r.On("systemctl", "show").Responds(states(box.DevServerUnit("opencode")))
	r.On("systemctl", "list-units").Prints("").Once()
	r.On("systemctl", "list-units").Prints(openTUI)
	r.On("systemctl", "stop").Exits(0)
	st, _, err := Idle(context.Background(), Deps{FS: sys.OSFS{}, Run: r, Now: func() time.Time { return now }}, p, "opencode")
	if err != nil || st != IdleKept {
		t.Fatalf("state %d (%v), want kept", st, err)
	}
	if calls := strings.Join(r.Calls(), "\n"); strings.Contains(calls, "stop") {
		t.Errorf("stopped under a session that opened:\n%s", calls)
	}
}

func TestTheIdleTickSaysWhatItDid(t *testing.T) {
	for st, want := range map[IdleState]string{
		IdleGone:     "abox-dev-opencode.service does not run: abox-dev-opencode-idle.timer stopped",
		IdleAttached: "abox-dev-opencode.service: a session is open",
		IdleKept:     "abox-dev-opencode.service: no session open for 12 minutes; it stops after 60",
		IdleStopped:  "abox-dev-opencode.service stopped: no session open for 12 minutes",
	} {
		if got := IdleLine("opencode", st, 12*time.Minute+30*time.Second); got != want {
			t.Errorf("%d: %q, want %q", st, got, want)
		}
	}
}
