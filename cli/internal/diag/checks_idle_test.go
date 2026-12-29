package diag

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

const harnessSocket = "abox-opencode-agent-harness-1.socket"

// recordOnUse: OpenCode's record carries its release manifest, so its service starts on use, and its
// socket unit is written; the harness rests: its service inactive, its socket listening.
func (w *phase2World) recordOnUse() *ext.Manifest {
	w.t.Helper()
	w.writeManifest(w.onUse(boxInstalled))
	w.write("etc/systemd/system/"+harnessSocket, "[Socket]\n", 0o644)
	w.inactive["abox-opencode.service"], w.enabled["abox-opencode.service"] = true, "static"
	m, err := ext.Parse(w.openCodeManifest(), "")
	if err != nil {
		w.t.Fatal(err)
	}
	return m
}

// onUse: extensions with OpenCode's record carrying its release manifest, as every recorded box has it.
func (w *phase2World) onUse(extensions string) string {
	w.t.Helper()
	var compact bytes.Buffer
	if err := json.Compact(&compact, w.openCodeManifest()); err != nil {
		w.t.Fatal(err)
	}
	const rec = `"opencode":{"v":3,"origin":"abox","version":"1.0.0","status":"installed",`
	if !strings.Contains(extensions, rec) {
		w.t.Fatal("no OpenCode record to give its manifest")
	}
	return strings.Replace(extensions, rec, rec+`"manifest":`+compact.String()+`,`, 1)
}

func (w *phase2World) openCodeManifest() []byte {
	w.t.Helper()
	data, err := os.ReadFile("../../../extensions/opencode/extension.json")
	if err != nil {
		w.t.Fatal(err)
	}
	return data
}

// A harness at rest: its unit needs no enabling and is idle, its socket must survive a reboot and listen.
func TestTheDoctorTakesAnIdleHarnessForNoProblem(t *testing.T) {
	w := newPhase2World(t)
	w.recordOnUse()
	w.mark = len(w.run.Calls())
	wantChecks(t, w.checkup((*Doctor).checkUnits).Checks, ok("unit files", "installed (server, daemon, web)"),
		ok("units enabled", "survive reboot"), ok("units active", "running; abox-opencode.service is idle (starts on use)"))
	if want := "systemctl show -p ActiveState -p UnitFileState abox-opencode.service " + harnessSocket +
		" abox-agentd.service abox-web.service abox-workspace.socket abox-admin.socket"; !slices.Contains(w.run.Calls()[w.mark:], want) {
		t.Errorf("systemd was not asked %q: %q", want, w.run.Calls()[w.mark:])
	}
	// nothing starts it: its socket down or not enabled is the failure
	w = newPhase2World(t)
	w.recordOnUse()
	w.inactive[harnessSocket], w.enabled[harnessSocket] = true, "disabled"
	wantChecks(t, w.checkup((*Doctor).checkUnits).Checks, ok("unit files", "installed (server, daemon, web)"),
		fail("units enabled", "not enabled: "+harnessSocket), fail("units active", "not active: abox-opencode.service "+harnessSocket))
	// an extension's unit row
	w = newPhase2World(t)
	w.recordOnUse()
	w.inactive["abox-opencode.service"] = false
	if st, detail := w.d.unitActive("abox-opencode.service"); st != StatusOK || detail != "abox-opencode.service is active" {
		t.Errorf("a running harness: %s %s", st, detail)
	}
	w.inactive["abox-opencode.service"] = true
	if st, detail := w.d.unitActive("abox-opencode.service"); st != StatusOK || detail != "abox-opencode.service is idle (starts on use)" {
		t.Errorf("an idle harness: %s %s", st, detail)
	}
	w.inactive[harnessSocket] = true
	if st, _ := w.d.unitActive("abox-opencode.service"); st != StatusFail {
		t.Errorf("an inactive harness whose socket is down: %s", st)
	}
}

// The doctor asks an idle harness nothing (its socket would start it): no probe, no /health on its socket.
func TestTheDoctorAsksAnIdleHarnessNothing(t *testing.T) {
	w := newPhase2World(t)
	w.live(`{"ok":true,"version":"2.4.0","pid":4242,"instance":"4242","model":"deepseek/deepseek-flash"}`+"\n", 0)
	w.recordOnUse()
	w.mark = len(w.run.Calls())
	wantChecks(t, w.checkup((*Doctor).checkServer).Checks,
		ok("OpenCode server", "idle (starts on use): not asked, which would start it. agentd checks its models at its first run").of("opencode"))
	for _, c := range w.run.Calls()[w.mark:] {
		if strings.Contains(c, "doctor.ts") {
			t.Errorf("the idle harness was probed: %q", c)
		}
	}
	w.inactive["abox-opencode.service"] = false
	wantChecks(t, w.only((*Doctor).checkServer), ok("OpenCode server", "v2.4.0, instance 4242, model deepseek/deepseek-flash").of("opencode"))

	// its contract's socket: checked, not asked
	const folder, socket = "/run/abox-svc/agent-harness-1", "/run/abox-svc/agent-harness-1/opencode.sock"
	w = newPhase2World(t)
	m := w.recordOnUse()
	w.newDoctorAs(true)
	w.groupLines = map[string]string{"abox-agent-harness-1": "abox-agent-harness-1:x:998:abox"}
	var dialed []string
	w.d.opt.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialed = append(dialed, addr)
		return nil, fmt.Errorf("no socket %s", addr)
	}
	w.d.s.FS = socketFS{FS: w.d.s.FS, socks: map[string]fakeSocket{
		w.p.Root + folder: {mode: 0o750, gid: 998, dir: true},
		w.p.Root + socket: {mode: 0o660, gid: 998}}}
	wantChecks(t, w.only(func(d *Doctor) { d.checkProvided("extension opencode", m, ext.HarnessContract) }),
		ok("extension opencode", "provides agent-harness@1: "+w.p.Root+socket+" is root's and abox-agent-harness-1's, mode 0660, "+
			"and listens; abox-opencode.service is idle (starts on use)").of("opencode"))
	if len(dialed) > 0 {
		t.Errorf("the idle harness's socket was dialed: %q", dialed)
	}
	w.inactive["abox-opencode.service"] = false
	if got := w.only(func(d *Doctor) { d.checkProvided("extension opencode", m, ext.HarnessContract) }); len(got) != 1 ||
		!strings.Contains(got[0].Detail, "does not answer /health") || len(dialed) != 1 {
		t.Errorf("a running harness is not asked: %+v, dialed %q", got, dialed)
	}
}

// doctor --fix enables and starts a harness's socket that is down (its units row fails), never its service; a socket
// that listens is left as it is.
func TestTheRepairStartsAHarnessSocketThatIsDown(t *testing.T) {
	w := fixWorld(t)
	w.recordOnUse()
	w.converged()
	fix := func() []string {
		w.mark = len(w.run.Calls())
		lines := &repairLines{}
		var details, warnings strings.Builder
		if err := w.d.Fix(Repair{Steps: lines, Details: &details, Warn: &warnings}); err != nil {
			t.Fatal(err)
		}
		for _, c := range w.run.Calls()[w.mark:] {
			if strings.HasPrefix(c, "systemctl ") && strings.Contains(c, "abox-opencode.service") && !strings.HasPrefix(c, "systemctl show") &&
				!strings.HasPrefix(c, "systemctl is-active") {
				t.Errorf("the idle harness's service was touched: %q", c)
			}
		}
		return lines.said
	}
	if said := fix(); slices.Contains(w.run.Calls()[w.mark:], "systemctl enable --now "+harnessSocket) {
		t.Errorf("a socket that listens was started: %q", said)
	}
	w.inactive[harnessSocket] = true
	said := fix()
	if !slices.Contains(w.run.Calls()[w.mark:], "systemctl enable --now "+harnessSocket) ||
		!slices.ContainsFunc(said, func(l string) bool { return strings.HasSuffix(l, harnessSocket+" started") }) {
		t.Errorf("a socket that is down was not started: %q, %q", said, w.run.Calls()[w.mark:])
	}
}
