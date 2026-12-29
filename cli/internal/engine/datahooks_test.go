package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

func TestTheDataHooksRunner(t *testing.T) {
	w := newExtWorld(t)
	w.mustApply(w.desired(extTestConfig))
	m, dir := w.e.Cat["ext-test"], t.TempDir()

	if ok, err := w.e.BackupData(m, filepath.Join(dir, "a")); !ok || err != nil || w.backupTimeout != DataHookTimeout {
		t.Fatalf("backup: %v %v, timeout %v", ok, err, w.backupTimeout)
	}
	w.emptyBackup = true
	if ok, err := w.e.BackupData(m, filepath.Join(dir, "b")); ok || err != nil {
		t.Fatalf("an empty backup: %v %v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "b")); err == nil {
		t.Error("an empty backup left its folder")
	}
	if got, err := w.e.ExtensionArchive(m, filepath.Join(dir, "c"), "x"); got != "" || err != nil {
		t.Errorf("an empty archive: %q %v", got, err)
	}
	if ok, err := w.e.RestoreData(m, filepath.Join(dir, "b")); ok || err != nil || w.run.Called(filepath.Join(w.catalog, "ext-test/hooks/restore")) {
		t.Errorf("a restore of nothing ran: %v %v", ok, err)
	}
}

// A restore stops the extension's own units (its sockets first, so none starts a service again) before the hook, which
// replaces the data they hold open, and starts them after it, also when the hook fails or a unit does not stop.
func TestARestoreRunsWithTheUnitsStopped(t *testing.T) {
	for _, c := range []struct {
		name             string
		hookFails, stuck bool
	}{{name: "restored"}, {name: "the hook fails", hookFails: true}, {name: "a unit does not stop", stuck: true}} {
		t.Run(c.name, func(t *testing.T) {
			w := newExtWorld(t)
			w.mustApply(w.desired(extTestConfig))
			m, src := w.e.Cat["ext-test"], t.TempDir()
			writeTestFile(t, filepath.Join(src, "dump"), "rows", 0o600)
			var got []string
			w.run.OnFirst(func(c sys.Cmd) bool { return c.Name == filepath.Join(w.catalog, "ext-test/hooks/restore") }).Responds(func(sys.Cmd) sys.Result {
				got = append(got, "hook")
				return sys.Result{ExitCode: boolInt(c.hookFails)}
			})
			note := func(call sys.Cmd) sys.Result {
				verb, unit := call.Args[len(call.Args)-2], call.Args[len(call.Args)-1]
				if verb == "stop" || verb == "start" {
					got = append(got, verb+" "+unit)
				}
				return sys.Result{ExitCode: boolInt(c.stuck && verb == "stop" && unit == "abox-ext-test.service")}
			}
			w.onSystemctl, w.onAgents = note, note
			_, err := w.e.RestoreData(m, src)
			if (err != nil) != (c.hookFails || c.stuck) {
				t.Errorf("error %v", err)
			}
			units := append(socketsFirst(m), m.AgentsServiceUnits()...)
			if len(units) != 5 || !strings.HasSuffix(units[0], ".socket") {
				t.Fatalf("ext-test's units %q", units)
			}
			var want []string
			stopped := units
			if c.stuck {
				stopped = units[:slices.Index(units, "abox-ext-test.service")+1]
			}
			for _, u := range stopped {
				want = append(want, "stop "+u)
			}
			if !c.stuck {
				want = append(want, "hook")
			}
			for _, u := range stopped {
				want = append(want, "start "+u)
			}
			if !slices.Equal(got, want) {
				t.Errorf("got  %q\nwant %q", got, want)
			}
		})
	}
}

// ctxRunner refuses a call whose context has ended, as the real runner does.
type ctxRunner struct{ sys.Runner }

func (r ctxRunner) Run(ctx context.Context, c sys.Cmd) (sys.Result, error) {
	if err := ctx.Err(); err != nil {
		return sys.Result{}, err
	}
	return r.Runner.Run(ctx, c)
}

// A restore that a signal interrupts starts the units again, but none that was stopped before it. One whose unit does not start again is an error, and one whose
// agents' unit does not stop never runs its hook. A unit that is not there is no failure, and is not started.
func TestARestoreSaysWhichUnitFailedAndStartsThemWhenInterrupted(t *testing.T) {
	for _, c := range []struct {
		name, verb, unit string
		exit             int
		fails, runs      bool
	}{
		{name: "interrupted", runs: true},
		{"a unit the admin stopped", "show", "abox-ext-test.service", 0, false, true},
		{"an agents' unit the admin stopped", "show", "", 0, false, true},
		{"a unit does not start", "start", "abox-ext-test.service", 1, true, true},
		{"an agents' unit does not stop", "stop", "", 1, true, false},
		{"a unit is not there", "stop", "abox-ext-test.service", 5, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newExtWorld(t)
			w.mustApply(w.desired(extTestConfig))
			m, src := w.e.Cat["ext-test"], t.TempDir()
			writeTestFile(t, filepath.Join(src, "dump"), "rows", 0o600)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			// as extflow.Engine composes it: the hook runs to its end, and no new command starts after the signal
			runner := sys.StopAfter{Runner: ctxRunner{w.run}, Stop: ctx}
			w.e.S.Runner, w.e.B.S.Runner = runner, runner
			w.e.Ctx, w.e.B.Ctx = ctx, ctx
			hook, started := false, []string{}
			w.run.OnFirst(func(c sys.Cmd) bool { return c.Name == filepath.Join(w.catalog, "ext-test/hooks/restore") }).Responds(func(sys.Cmd) sys.Result {
				hook = true
				if c.verb == "" {
					cancel()
				}
				return sys.Result{}
			})
			answer := func(agents bool) func(sys.Cmd) sys.Result {
				return func(call sys.Cmd) sys.Result {
					verb, unit := call.Args[len(call.Args)-2], call.Args[len(call.Args)-1]
					if verb == "start" {
						started = append(started, unit)
					}
					if verb == "ActiveState" {
						state := "active"
						if c.verb == "show" && (unit == c.unit || c.unit == "" && agents) {
							state = "inactive"
						}
						return sys.Result{Stdout: []byte("ActiveState=" + state + "\n")}
					}
					if verb == c.verb && (unit == c.unit || c.unit == "" && agents) {
						return sys.Result{ExitCode: c.exit}
					}
					return sys.Result{}
				}
			}
			w.onSystemctl, w.onAgents = answer(false), answer(true)
			_, err := w.e.RestoreData(m, src)
			if c.verb != "" && (err != nil) != c.fails {
				t.Errorf("error %v", err)
			}
			if hook != c.runs {
				t.Errorf("the hook ran: %v", hook)
			}
			agents := m.AgentsServiceUnits()
			if len(agents) == 0 {
				t.Fatal("no agents' unit")
			}
			for _, u := range slices.Concat(socketsFirst(m), agents) {
				named := u == c.unit || c.unit == "" && slices.Contains(agents, u)
				if down := named && (c.exit == 5 || c.verb == "show"); slices.Contains(started, u) == down {
					t.Errorf("%s: started %q", u, started)
				}
			}
		})
	}
}

// ext restore's choice lists an extension's own archives as backup orders them: by time, then the sequence of a second
// archive in one second, so the newer of two same-second archives comes first.
func TestExtArchivesPutTheNewerOfTwoSameSecondArchivesFirst(t *testing.T) {
	root := t.TempDir()
	e := &Extensions{P: box.Paths{Root: root}}
	own := filepath.Join(FinalBackups(e.P), "ext-a")
	if err := os.MkdirAll(own, 0o700); err != nil {
		t.Fatal(err)
	}
	names := []string{"ext-a-20261121T033000Z.tar.gz", "ext-a-20261121T033000Z.1.tar.gz", "final-20261121T033000Z.2.tar.gz", "ext-a-20261120T080000Z.tar.gz"}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(own, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, a := range e.ExtArchives("ext-a") {
		got = append(got, filepath.Base(a))
	}
	want := []string{"final-20261121T033000Z.2.tar.gz", "ext-a-20261121T033000Z.1.tar.gz", "ext-a-20261121T033000Z.tar.gz", "ext-a-20261120T080000Z.tar.gz"}
	if !slices.Equal(got, want) {
		t.Fatalf("archives %q, want %q", got, want)
	}
}
