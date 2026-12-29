package life

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// fakeSystemd answers `systemctl show` per unit from sequences; the last answer repeats.
type fakeSystemd struct {
	state, id, restarts map[string][]string
}

func (f *fakeSystemd) answer(c sys.Cmd) sys.Result {
	if len(c.Args) != 5 {
		return sys.Result{ExitCode: 1}
	}
	seqs := f.id
	switch c.Args[2] {
	case "ActiveState":
		seqs = f.state
	case "NRestarts":
		seqs = f.restarts
	}
	seq := seqs[c.Args[4]]
	if len(seq) == 0 {
		if c.Args[2] == "ActiveState" {
			return sys.Result{Stdout: []byte("inactive\n")}
		}
		return sys.Result{Stdout: []byte("\n")}
	}
	next := seq[0]
	if len(seq) > 1 {
		seqs[c.Args[4]] = seq[1:]
	}
	return sys.Result{Stdout: []byte(next + "\n")}
}

// The doctor runs a second time only when a unit was restarted under the first run.
func TestTheFinalCheckWaitsOutRestartingUnits(t *testing.T) {
	type world struct {
		in    *Install
		out   *strings.Builder
		slept int
	}
	newWorld := func(f *fakeSystemd) *world {
		in, run, _ := installWorld(t)
		in.Test = false
		// the installer's seed names the harness (no harness is a state: a box naming none waits for none)
		if err := os.MkdirAll(filepath.Dir(in.p.ConfigDeployed), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(in.p.ConfigDeployed, []byte(`{"extensions": {"opencode": {}}}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		w := &world{in: in, out: &strings.Builder{}}
		in.out, in.S.Out = w.out, w.out
		in.Sleep = func(d time.Duration) {
			if d != time.Second {
				t.Errorf("slept %v", d)
			}
			w.slept++
		}
		run.On("systemctl", "show").Responds(f.answer)
		return w
	}
	doctors := func(results ...bool) (func() bool, *int) {
		n := 0
		return func() bool {
			n++
			if n > len(results) {
				t.Fatalf("the doctor ran %d times", n)
			}
			return results[n-1]
		}, &n
	}
	active := func() map[string][]string {
		return map[string][]string{"abox-opencode.service": {"active"}, "abox-agentd.service": {"active"}, "abox-web.service": {"active"}}
	}
	ids := func() map[string][]string {
		return map[string][]string{"abox-opencode.service": {"a"}, "abox-agentd.service": {"b"}, "abox-web.service": {"c"}}
	}

	w := newWorld(&fakeSystemd{state: active(), id: ids()})
	doctor, n := doctors(true)
	if !w.in.finalCheck(doctor) || *n != 1 || w.out.String() != "" || w.slept != 0 {
		t.Errorf("settled: %d runs, %d sleeps, %q", *n, w.slept, w.out.String())
	}

	states := active()
	states["abox-agentd.service"] = []string{"activating", "activating", "active"}
	w = newWorld(&fakeSystemd{state: states, id: ids()})
	doctor, n = doctors(true)
	if !w.in.finalCheck(doctor) || *n != 1 || w.slept != 2 ||
		w.out.String() != "   waiting for abox-agentd.service, which systemd is starting\n" {
		t.Errorf("starting: %d runs, %d sleeps, %q", *n, w.slept, w.out.String())
	}

	id := ids()
	id["abox-web.service"] = []string{"c", "c2"}
	w = newWorld(&fakeSystemd{state: active(), id: id})
	doctor, n = doctors(false, true)
	if !w.in.finalCheck(doctor) || *n != 2 || w.out.String() != "   abox-web.service was restarted while the doctor ran. The doctor runs again now that it is active\n" {
		t.Errorf("restarted: %d runs, %q", *n, w.out.String())
	}
	id = ids()
	id["abox-web.service"] = []string{"c", "c2"}
	w = newWorld(&fakeSystemd{state: active(), id: id, restarts: map[string][]string{"abox-web.service": {"2", "0"}}})
	doctor, n = doctors(false, true)
	if !w.in.finalCheck(doctor) || *n != 2 {
		t.Errorf("an explicit restart after a failure: %d runs, %q", *n, w.out.String())
	}
	// a unit that keeps failing is not a restart under the doctor: systemd restarts it after each failure (a new
	// invocation each time), which NRestarts counts; the doctor's failure stands
	id = ids()
	id["abox-web.service"] = []string{"c", "c2"}
	w = newWorld(&fakeSystemd{state: active(), id: id, restarts: map[string][]string{"abox-web.service": {"3", "5"}}})
	doctor, n = doctors(false)
	if w.in.finalCheck(doctor) || *n != 1 || w.out.String() != "" {
		t.Errorf("a crash loop: %d runs, %q", *n, w.out.String())
	}
	id = ids()
	id["abox-web.service"] = []string{"c", "c2"}
	states = active()
	states["abox-web.service"] = []string{"active", "activating", "failed"}
	w = newWorld(&fakeSystemd{state: states, id: id})
	doctor, n = doctors(false)
	if w.in.finalCheck(doctor) || *n != 1 || strings.Contains(w.out.String(), "restarted") ||
		w.out.String() != "   waiting for abox-web.service, which systemd is starting\n" {
		t.Errorf("not back: %d runs, %q", *n, w.out.String())
	}
	id = ids()
	id["abox-web.service"] = []string{"c", "c2"}
	w = newWorld(&fakeSystemd{state: active(), id: id})
	doctor, n = doctors(false, false)
	if w.in.finalCheck(doctor) || *n != 2 {
		t.Errorf("restarted, failing again: %d runs", *n)
	}
	w = newWorld(&fakeSystemd{state: active(), id: ids()})
	doctor, n = doctors(false)
	if w.in.finalCheck(doctor) || *n != 1 || strings.Contains(w.out.String(), "restarted") {
		t.Errorf("a real failure: %d runs, %q", *n, w.out.String())
	}

	states = active()
	states["abox-opencode.service"] = []string{"deactivating"}
	w = newWorld(&fakeSystemd{state: states, id: ids()})
	doctor, n = doctors(true)
	if !w.in.finalCheck(doctor) || w.slept != int(settleFor/time.Second) ||
		w.out.String() != "   waiting for abox-opencode.service, which systemd is stopping or reloading\n" {
		t.Errorf("bounded: %d sleeps, %q", w.slept, w.out.String())
	}

	in, run, _ := installWorld(t)
	before := len(run.Calls())
	doctor, n = doctors(false)
	if in.finalCheck(doctor) || *n != 1 || len(run.Calls()) != before {
		t.Errorf("test mode: %d runs, calls %v", *n, run.Calls()[before:])
	}
}
