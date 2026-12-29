package apply

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// recordOpenCode: the box holds OpenCode's record, its release manifest.
func recordOpenCode(t *testing.T, b *Box) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repo(t), "extensions", "opencode", "extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	in, err := box.LoadInstance(sys.OSFS{}, b.P.Instance)
	if err != nil {
		t.Fatal(err)
	}
	state, _ := ext.StateOf(in)
	if state == nil {
		state = ext.State{}
	}
	state["opencode"] = ext.Installed{V: ext.RecordVersion, Origin: ext.OriginAbox, Version: "1", Status: ext.StatusInstalled, Manifest: data}
	if err := ext.SetRecords(in, state, nil); err != nil {
		t.Fatal(err)
	}
	out, err := in.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, b.P.Instance, string(out))
}

// A harness's service starts on use: an idle one is never enabled, started or restarted by an apply (it
// reads its inputs when its socket starts it); a running one restarts for a changed input.
func TestAnIdleHarnessIsLeftIdle(t *testing.T) {
	idle := true
	w, f := coreWorld(t, func(f *systest.FakeRunner) {
		f.On("systemctl", "is-active", "--quiet", serverUnit).Responds(func(sys.Cmd) sys.Result {
			if idle {
				return sys.Result{ExitCode: 3}
			}
			return sys.Result{}
		})
	})
	recordOpenCode(t, w.b)
	if !StartsOnUse(w.b.S.FS, w.b.P, serverUnit) || StartsOnUse(w.b.S.FS, w.b.P, agentUnit) {
		t.Fatal("OpenCode's service does not start on use, or agentd does")
	}
	change := func() {
		writeFile(t, filepath.Join(ocDir(w.b), "opencode.jsonc"), "{\"changed\": "+map[bool]string{true: "1", false: "2"}[idle]+"}\n")
	}
	change()
	mark := len(f.Calls())
	acts, err := w.b.Units.SettleCore(CoreSettle{})
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(acts, func(a UnitAction) bool { return a.Unit == serverUnit }); i < 0 || acts[i].Action != ActionNone {
		t.Errorf("an idle harness is settled with %+v", acts)
	}
	w.b.Units.Ensure(serverUnit)
	if !w.b.Units.Restart(serverUnit) {
		t.Error("an idle harness's restart failed")
	}
	for _, c := range f.Calls()[mark:] {
		if slices.Contains([]string{"systemctl restart " + serverUnit, "systemctl start " + serverUnit, "systemctl enable " + serverUnit}, c) {
			t.Errorf("an idle harness was woken: %q", f.Calls()[mark:])
		}
	}
	idle = false
	change()
	mark = len(f.Calls())
	if _, err := w.b.Units.SettleCore(CoreSettle{}); err != nil {
		t.Fatal(err)
	}
	if got := actions(f, mark); !slices.Contains(got, "restart "+serverUnit) {
		t.Errorf("a running harness was not restarted for a changed input: %q", got)
	}
}

// A harness's service at rest is idle: inactive while the socket that starts it listens. Failed, or with
// its socket down, it is not (nothing would start it), and a unit that does not start on use never is. Only systemd is
// asked.
func TestAHarnessAtRestIsIdle(t *testing.T) {
	service, socket := "inactive", "active"
	w, f := coreWorld(t, func(f *systest.FakeRunner) {
		f.On("systemctl", "show", "-p", "ActiveState", "-p", "UnitFileState").Responds(func(c sys.Cmd) sys.Result {
			return systest.ShowStates(c, func(u string) (string, string) {
				return map[bool]string{true: socket, false: service}[strings.HasSuffix(u, ".socket")], "static"
			})
		})
	})
	recordOpenCode(t, w.b)
	idle := func() bool { return IdleOnUse(t.Context(), w.b.S.Runner, w.b.S.FS, w.b.P, serverUnit) }
	if got := OnUseSocketsAt(w.b.S.FS, w.b.P, serverUnit); !slices.Equal(got, []string{"abox-opencode-agent-harness-1.socket"}) {
		t.Fatalf("OpenCode's sockets: %q", got)
	}
	if !idle() {
		t.Error("an inactive harness whose socket listens is not idle")
	}
	if !slices.Contains(f.Calls(), "systemctl show -p ActiveState -p UnitFileState "+serverUnit+" abox-opencode-agent-harness-1.socket") {
		t.Errorf("systemd was not asked: %q", f.Calls())
	}
	for _, c := range []struct{ service, socket string }{{"failed", "active"}, {"inactive", "inactive"}, {"active", "active"}, {"activating", "active"}} {
		if service, socket = c.service, c.socket; idle() {
			t.Errorf("service %s, socket %s: idle", service, socket)
		}
	}
	service, socket = "inactive", "active"
	if IdleOnUse(t.Context(), w.b.S.Runner, w.b.S.FS, w.b.P, agentUnit) || OnUseSocketsAt(w.b.S.FS, w.b.P, agentUnit) != nil {
		t.Error("agentd is idle, or has on-use sockets")
	}
}
