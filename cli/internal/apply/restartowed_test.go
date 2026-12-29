package apply

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// restartWorld: a deployed box with server and agentd units, the given status file, and systemd's is-active for agentd.
func restartWorld(t *testing.T, status *string, agentdActive bool) (*world, *systest.FakeRunner) {
	t.Helper()
	w, f := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	if !agentdActive {
		f.On("systemctl", "is-active", "--quiet", agentUnit).Exits(3)
	}
	for _, tool := range []string{"systemctl", "rsync", "chmod", "bash", filepath.Join(w.b.P.Tree, "runner", "node_modules", ".bin", "tsx")} {
		f.On(tool)
	}
	w.env["PATH"] = os.Getenv("PATH")
	for _, unit := range []string{serverUnit, agentUnit} {
		if err := os.WriteFile(filepath.Join(w.b.P.Systemd, unit), []byte("unit\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if status != nil {
		writeStatus(t, w, *status)
	}
	return w, f
}

func writeStatus(t *testing.T, w *world, status string) {
	t.Helper()
	dir := box.AgentdStateDir(w.b.P)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}
}

// restarts: the restart, reload and start calls in order, without enables and is-active.
func restarts(calls []string) []string {
	var out []string
	for _, c := range calls {
		if strings.HasPrefix(c, "systemctl restart ") || strings.HasPrefix(c, "systemctl reload ") ||
			strings.HasPrefix(c, "systemctl start abox-") {
			out = append(out, strings.TrimPrefix(c, "systemctl "))
		}
	}
	return out
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

const twoInFlight = `{"state":"running","runs":[{"run_id":"a","phase":"building"},{"run_id":"b","phase":"triaging"},` +
	`{"run_id":"c","phase":"waiting"}]}`

// An owed server restart happens at once with no run in flight (then agentd reloads); with runs in flight it is owed
// instead: owed file, record, no restart, and the line saying new runs wait.
func TestTheServerRestartsBetweenRuns(t *testing.T) {
	idle := `{"state":"idle","runs":[]}`
	waitingOnly := `{"state":"running","runs":[{"run_id":"c","phase":"waiting"}]}`
	for _, c := range []struct {
		name         string
		status       *string
		agentdActive bool
		now          bool
		said         string
	}{
		{"no status file", nil, true, true, ""},
		{"nothing in flight", &idle, true, true, ""},
		{"a waiting run holds no session", &waitingOnly, true, true, ""},
		{"runs listed and agentd stopped", ptr(twoInFlight), false, true, ""},
		{"two runs in flight", ptr(twoInFlight), true, false, "the OpenCode server restarts when the 2 running runs finish; new runs wait"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, f := restartWorld(t, nil, c.agentdActive)
			source := filepath.Join(w.root, "admin.json")
			data, _ := os.ReadFile(w.b.P.ConfigDeployed)
			if err := os.WriteFile(source, data, 0o600); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := w.b.Apply(source, false); err != nil {
					t.Fatalf("%v\n%s", err, w.err.String())
				}
			}
			if c.status != nil {
				writeStatus(t, w, *c.status)
			}
			settled := len(f.Calls())
			after := func() []string { return f.Calls()[settled:] }
			w.out.Reset()
			w.b.Extensions = func(*box.Config) error { w.b.ServerOwed = true; return nil }
			if err := w.b.Apply(source, false); err != nil {
				t.Fatalf("%v\n%s", err, w.err.String())
			}
			owed := box.RestartOwedFile(w.b.P)
			if c.now {
				then := "reload " + agentUnit
				if !c.agentdActive {
					then = "start " + agentUnit
				}
				if got := restarts(after()); !slices.Equal(got, []string{"restart " + serverUnit, then}) {
					t.Errorf("restarts %v", got)
				}
				if rec := coreRecord(t, w, serverUnit); exists(owed) || rec.Owed != "" {
					t.Errorf("owed %v, record %+v", exists(owed), rec)
				}
				return
			}
			if got := restarts(after()); len(got) != 0 {
				t.Errorf("restarted under the runs: %v", got)
			}
			if !strings.Contains(w.out.String(), "   abox-opencode.service: restart when 2 runs finish ("+WhyRuntime+"); new runs wait\n") {
				t.Errorf("not said:\n%s", w.out.String())
			}
			o, ok := ReadRestartOwed(sys.OSFS{}, w.b.P)
			if !ok || len(o.Units) != 1 || o.Units[0].Unit != serverUnit || o.Units[0].As != "" ||
				o.Units[0].Reason != "config sync changed what the server runs with (a plugin's runtime)" || o.Units[0].At == "" {
				t.Errorf("owed %v %+v", ok, o)
			}
			if rec := coreRecord(t, w, serverUnit); rec.Owed != ext.OweRestart || rec.Inputs == nil {
				t.Errorf("the server's record %+v", rec)
			}

			writeStatus(t, w, idle)
			w.b.Extensions = func(*box.Config) error { return nil }
			w.b.ServerOwed = false
			w.out.Reset()
			before := len(f.Calls())
			if err := w.b.Apply(source, false); err != nil {
				t.Fatal(err)
			}
			if again := restarts(f.Calls()[before:]); !slices.Equal(again, []string{"restart " + serverUnit, "reload " + agentUnit}) {
				t.Errorf("the owed restart: %v\n%s", again, w.out.String())
			}
			if !strings.Contains(w.out.String(), "the harness server still needs a restart") ||
				!strings.Contains(w.out.String(), "   abox-agentd.service: reload (abox-opencode.service restarted)\n") {
				t.Errorf("%s", w.out.String())
			}
			if rec := coreRecord(t, w, serverUnit); exists(owed) || rec.Owed != "" {
				t.Errorf("still owed after the restart: %+v", rec)
			}
		})
	}
}

// abox restart-owed trusts neither file: it restarts listed units only when status.json shows no run in flight, agents'
// units first, the server last, agentd reloaded; a failed one stays owed. The idle signal is always removed.
func TestTheOwedRestartsTrustNeitherFile(t *testing.T) {
	idle := `{"state":"idle","runs":[]}`
	const restartDocker, restartServer, reloadAgentd = "--user restart docker.service", "restart " + serverUnit, "reload " + agentUnit
	docker := OwedUnit{Unit: "docker.service", As: ext.AsAgents, Reason: "extension docker: its unit changed"}
	for _, c := range []struct {
		name     string
		owed     []OwedUnit
		file     string // the owed file as written, when not owed's
		status   string
		dockerOK bool
		want     []string
		left     []string // the units still owed
	}{
		{"the server, nothing in flight", []OwedUnit{{Unit: serverUnit, Reason: "provider deepseek's new key"}}, "", idle, true,
			[]string{restartServer, reloadAgentd}, nil},
		{"the server and the agents' Docker: Docker first, then the server, then agentd's reload",
			[]OwedUnit{{Unit: serverUnit, Reason: "provider deepseek's new key"}, docker}, "", idle, true,
			[]string{restartDocker, restartServer, reloadAgentd}, nil},
		{"the agents' Docker alone: agentd is not reloaded", []OwedUnit{docker}, "", idle, true, []string{restartDocker}, nil},
		{"a restart that fails stays owed", []OwedUnit{docker, {Unit: serverUnit}}, "", idle, false,
			[]string{restartDocker, restartServer, reloadAgentd}, []string{"docker (agents)"}},
		{"owed, a run in flight", []OwedUnit{docker, {Unit: serverUnit}}, "", twoInFlight, true, nil, []string{serverUnit, "docker (agents)"}},
		{"a forged idle signal, nothing owed", nil, "", idle, true, nil, nil},
		{"an owed file that is not abox's: the server's", nil, "owed\n", idle, true, []string{restartServer, reloadAgentd}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, _ := restartWorld(t, &c.status, true)
			f := &systest.FakeRunner{}
			if !c.dockerOK {
				f.OnCmd(func(cmd sys.Cmd) bool {
					return strings.HasSuffix(strings.Join(cmd.Args, " "), "systemctl --user restart docker.service")
				}).Exits(1)
			}
			f.On("env")
			f.On("systemctl")
			w.b.S.Runner = f
			signal := box.IdleFile(w.b.P)
			if err := os.WriteFile(signal, []byte("now\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			w.b.S.Now = func() time.Time { return time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC) }
			for _, u := range c.owed {
				if err := w.b.OweRestart(u); err != nil {
					t.Fatal(err)
				}
			}
			if c.file != "" {
				writeFile(t, box.RestartOwedFile(w.b.P), c.file)
			}
			mark := len(f.Calls())
			restarted := w.b.RestartOwedUnits()
			if got := ordered(f.Calls()[mark:]); !slices.Equal(got, c.want) {
				t.Errorf("did %q, want %q\n%s", got, c.want, w.out.String())
			}
			if restarted != (c.want != nil) {
				t.Errorf("restarted %v", restarted)
			}
			if exists(signal) {
				t.Error("the idle signal stayed")
			}
			o, ok := ReadRestartOwed(sys.OSFS{}, w.b.P)
			if !slices.Equal(o.Names(), c.left) || ok != (c.left != nil) {
				t.Errorf("still owed %v %q, want %q", ok, o.Names(), c.left)
			}
			switch {
			case c.want == nil && c.owed != nil:
				if !strings.Contains(w.out.String(), "restart owed: abox-opencode.service, docker (agents) (2 runs running). Each one restarts when no run is in flight") {
					t.Errorf("%s", w.out.String())
				}
			case c.want == nil:
				if len(f.Calls()) != mark {
					t.Errorf("a forged signal ran %v", f.Calls()[mark:])
				}
			case slices.Contains(c.want, restartServer):
				if got := f.Calls(); slices.Index(got, "systemctl daemon-reload") > slices.Index(got, "systemctl restart "+serverUnit) {
					t.Errorf("calls %v", got)
				}
				if rec := coreRecord(t, w, serverUnit); rec.Owed != "" || rec.Inputs == nil {
					t.Errorf("the server's record %+v", rec)
				}
			}
			if len(c.owed) > 0 && c.owed[0].Reason != "" && c.want != nil &&
				!strings.Contains(w.out.String(), "no run is in progress. Restarting "+c.owed[0].Name()+" ("+c.owed[0].Reason+")") {
				t.Errorf("%s", w.out.String())
			}
		})
	}
}

func ordered(calls []string) []string {
	var out []string
	for _, c := range calls {
		if i := strings.Index(c, "systemctl --user restart "); i >= 0 {
			out = append(out, "--user restart "+strings.TrimPrefix(c[i:], "systemctl --user restart "))
			continue
		}
		out = append(out, restarts([]string{c})...)
	}
	return out
}

// The owed file is root's in /etc/abox: a unit owed twice keeps its first reason and time; the file goes with the last.
func TestAnOwedRestartKeepsItsFirstReason(t *testing.T) {
	w, _ := restartWorld(t, nil, true)
	w.b.S.Now = func() time.Time { return time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC) }
	if err := w.b.OweServerRestart("first"); err != nil {
		t.Fatal(err)
	}
	w.b.S.Now = func() time.Time { return time.Date(2026, 11, 21, 13, 0, 0, 0, time.UTC) }
	if err := w.b.OweServerRestart("second"); err != nil {
		t.Fatal(err)
	}
	if err := w.b.OweRestart(OwedUnit{Unit: "docker.service", As: ext.AsAgents, Reason: "extension docker: its unit changed"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(box.RestartOwedFile(w.b.P))
	if want := `{"units":[{"unit":"abox-opencode.service","reason":"first","at":"2026-11-21T12:00:00Z"},` +
		`{"unit":"docker.service","as":"agents","reason":"extension docker: its unit changed","at":"2026-11-21T13:00:00Z"}]}` + "\n"; err != nil || string(data) != want {
		t.Errorf("%s %v\nwant %s", data, err, want)
	}
	if info, err := os.Stat(box.RestartOwedFile(w.b.P)); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("%v %v", info, err)
	}
	if rec := coreRecord(t, w, serverUnit); rec.Owed != ext.OweRestart {
		t.Errorf("the record %+v", rec)
	}
	w.b.ForgetOwed(OwedUnit{Unit: serverUnit})
	if o, _ := ReadRestartOwed(sys.OSFS{}, w.b.P); !slices.Equal(o.Names(), []string{"docker (agents)"}) {
		t.Errorf("left %q", o.Names())
	}
	w.b.ForgetOwed(OwedUnit{Unit: "docker.service", As: ext.AsAgents})
	if exists(box.RestartOwedFile(w.b.P)) {
		t.Error("not cleared")
	}
}

// A link at status.json is never followed out of the service account's home, and a non-agentd status counts no run.
func TestRunsInFlightReadsOnlyAgentdsOwnFile(t *testing.T) {
	w, _ := restartWorld(t, nil, true)
	outside := filepath.Join(w.root, "elsewhere.json")
	if err := os.WriteFile(outside, []byte(twoInFlight), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := box.AgentdStateDir(w.b.P)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "status.json")); err != nil {
		t.Fatal(err)
	}
	if n := runsInFlight(w.b.P, "", false); n != 0 {
		t.Errorf("followed the link: %d", n)
	}
	_ = os.Remove(filepath.Join(dir, "status.json"))
	for status, want := range map[string]int{twoInFlight: 2, "not json": 0, `{"runs":{}}`: 0, `{"runs":[{"phase":7}]}`: 1} {
		writeStatus(t, w, status)
		if n := runsInFlight(w.b.P, "", false); n != want {
			t.Errorf("%s: %d, want %d", status, n, want)
		}
	}
}

// Another harness's unit (a run may be on it) waits for the runs on it alone; the default's for every run; a
// repair, and a unit no run is on, wait for none; with agentd stopped no run is in flight.
func TestAnotherHarnesssRestartWaitsForTheRunsOnIt(t *testing.T) {
	status := `{"runs":[{"phase":"building","harness":"claude-code"},{"phase":"triaging","harness":"opencode"},` +
		`{"phase":"waiting","harness":"claude-code"},{"phase":"building"}]}`
	w, _ := restartWorld(t, &status, true)
	ctx := context.Background()
	for id, want := range map[string]int{"claude-code": 1, "opencode": 1, "": 3, "other": 0} {
		if n := RunsInFlightOnHarness(ctx, w.b.S.Runner, w.b.P, id); n != want {
			t.Errorf("runs on %q: %d, want %d", id, n, want)
		}
	}
	for _, c := range []struct {
		unit   ext.CoreUnit
		repair bool
		want   int
	}{
		{ext.CoreUnit{Unit: "abox-x.service", Harness: "claude-code"}, false, 1},
		{ext.CoreUnit{Unit: "abox-x.service", Harness: "claude-code"}, true, 0},
		{ext.CoreUnit{Unit: serverUnit, RunsUse: true}, false, 3},
		{ext.CoreUnit{Unit: agentUnit}, false, 0},
	} {
		if n := runsUsing(w.b, c.unit, c.repair); n != c.want {
			t.Errorf("%+v (repair %v): %d, want %d", c.unit, c.repair, n, c.want)
		}
	}
	stopped, _ := restartWorld(t, &status, false)
	if n := RunsInFlightOnHarness(ctx, stopped.b.S.Runner, stopped.b.P, "claude-code"); n != 0 {
		t.Errorf("agentd stopped: %d", n)
	}
}

// A removal waits for the runs waiting for a slot too: they start on the harness later.
func TestARemovalCountsTheWaitingRuns(t *testing.T) {
	status := `{"runs":[{"phase":"waiting","harness":"claude-code"},{"phase":"triaging","harness":"opencode"}]}`
	w, _ := restartWorld(t, &status, true)
	ctx := context.Background()
	for id, want := range map[string]int{"claude-code": 1, "opencode": 1, "": 2, "other": 0} {
		if n := RunsHeldOnHarness(ctx, w.b.S.Runner, w.b.P, id); n != want {
			t.Errorf("held on %q: %d, want %d", id, n, want)
		}
	}
	if n := RunsInFlightOnHarness(ctx, w.b.S.Runner, w.b.P, "claude-code"); n != 0 {
		t.Errorf("a restart counts the waiting run: %d", n)
	}
	stopped, _ := restartWorld(t, &status, false)
	if n := RunsHeldOnHarness(ctx, stopped.b.S.Runner, stopped.b.P, "claude-code"); n != 0 {
		t.Errorf("agentd stopped: %d", n)
	}
}

func ptr(s string) *string { return &s }
