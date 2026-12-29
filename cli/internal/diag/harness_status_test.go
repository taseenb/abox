package diag

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// twoHarnesses makes w a box with OpenCode (the default) and Claude beside it, claude being Claude's configuration,
// and systemd answering active for the units in active (any other: inactive).
func (w *doctorWorld) twoHarnesses(claude string, active ...string) {
	w.t.Helper()
	w.writeManifest(`,"extensions":{"opencode":` + string(clitest.HarnessRecord(w.t, clitest.ReleaseHarness("opencode"))) +
		`,"claude-code":` + string(clitest.HarnessRecord(w.t, clitest.ReleaseHarness("claude-code"))) + `}`)
	w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"extensions": {`,
		`"harness": "opencode", "extensions": {"claude-code": `+claude+`,`, 1), 0o644)
	w.write("etc/systemd/system/abox-claude-code.service", "[Service]\n", 0o644)
	w.run.On("systemctl", "show", "-p", "ActiveState", "-p", "UnitFileState").Responds(func(c sys.Cmd) sys.Result {
		return systest.ShowStates(c, func(unit string) (string, string) {
			if slices.Contains(active, unit) {
				return "active", "enabled"
			}
			return "inactive", "enabled"
		})
	})
}

// abox harness status's facts: each installed harness, the default first and marked, with its version,
// pins, models and the keys they miss, its credential, its service (idle when its socket waits), the person's server,
// the runs in flight on it and their spend, and its wiring; only keeps one. Nothing asks a harness.
func TestHarnessFactsSayEachInstalledHarness(t *testing.T) {
	w := newDoctorWorld(t)
	w.twoHarnesses(`{"models": {"default": "anthropic/claude-sonnet-5-5"}}`,
		ext.HarnessSocket("opencode"), "abox-claude-code.service", box.DevServerUnit("claude-code"))
	w.write(strings.TrimPrefix(box.AgentdStateFile(w.p, "status.json"), w.root+"/"), `{"runs":[`+
		`{"run_id":"r1","harness":"claude-code","cost_usd":0.5},`+
		`{"run_id":"r2","cost_usd":0.25},`+
		`{"run_id":"r3","waiting":{"reason":"slot"},"cost_usd":0}]}`, 0o644)

	w.run.On("systemctl", "show", "--timestamp=utc", "-p", "MemoryCurrent").Prints("MemoryCurrent=327155712\n")

	st := HarnessFacts(context.Background(), w.sess, w.p, false, "")
	if st.Default != "opencode" || len(st.Harnesses) != 2 {
		t.Fatalf("the harnesses: %+v", st)
	}
	cc, oc := st.Harnesses[0], st.Harnesses[1] // by id, the default not first
	if oc.ID != "opencode" || !oc.Default || oc.Name != "OpenCode" || cc.ID != "claude-code" || cc.Default || cc.Name != "Claude" {
		t.Errorf("the order and names: %s (%v), %s (%v)", oc.Name, oc.Default, cc.Name, cc.Default)
	}
	if oc.Version != "1.0.0" || len(cc.Pins) == 0 || cc.Pins[0].Name != "@anthropic-ai/claude-agent-sdk" || cc.Pins[0].Installed != "" {
		t.Errorf("the version and pins: %s %+v", oc.Version, cc.Pins)
	}
	// an active unit's memory, as systemd counts it; none asked of an idle or inactive one
	if oc.Service != (HarnessUnit{Unit: "abox-opencode.service", State: "idle"}) ||
		cc.Service != (HarnessUnit{Unit: "abox-claude-code.service", State: "active", MemoryBytes: 327155712}) {
		t.Errorf("the services: %+v %+v", oc.Service, cc.Service)
	}
	if oc.Server != (HarnessUnit{Unit: box.DevServerUnit("opencode"), State: "inactive"}) || cc.Server.State != "active" {
		t.Errorf("the servers: %+v %+v", oc.Server, cc.Server)
	}
	for _, c := range w.run.Calls() {
		if strings.Contains(c, "MemoryCurrent") && !strings.HasSuffix(c, " abox-claude-code.service") && !strings.HasSuffix(c, " "+box.DevServerUnit("claude-code")) {
			t.Errorf("memory asked of a unit that is not active: %s", c)
		}
	}
	if oc.Models[0].Ref != "deepseek/deepseek-flash" || oc.Models[0].Key != "sealed" || len(oc.MissingKeys) != 0 ||
		oc.Credential == nil || oc.Credential.Mode != "api-key" && oc.Credential.Mode != "keys" {
		t.Errorf("OpenCode's models: %+v %v %+v", oc.Models, oc.MissingKeys, oc.Credential)
	}
	if cc.Models[0].Ref != "anthropic/claude-sonnet-5-5" || cc.Models[0].Key != "sign-in" || len(cc.MissingKeys) != 0 ||
		cc.Credential == nil || cc.Credential.Mode != "sign-in" {
		t.Errorf("Claude's models: %+v %v %+v", cc.Models, cc.MissingKeys, cc.Credential)
	}
	// r2 has no harness: the default's; r3 waits, holding no slot
	if oc.Runs != (HarnessRuns{Running: 1, SpendToday: 0.25}) || cc.Runs != (HarnessRuns{Running: 1, SpendToday: 0.5}) {
		t.Errorf("the runs: %+v %+v", oc.Runs, cc.Runs)
	}
	if oc.Plugins == nil || oc.MCPServers == nil || oc.Unwired == nil || oc.Checks != nil {
		t.Errorf("the lists are never null, the checks are the op's: %+v", oc)
	}
	data, _ := json.Marshal(st)
	if !strings.Contains(string(data), `"harnesses":[{"id":"claude-code","name":"Claude","default":false,`) ||
		strings.Contains(string(data), `"checks"`) {
		t.Errorf("the JSON: %s", data)
	}

	only := HarnessFacts(context.Background(), w.sess, w.p, false, "claude-code")
	if len(only.Harnesses) != 1 || only.Harnesses[0].ID != "claude-code" || only.Default != "opencode" {
		t.Errorf("only claude-code: %+v", only)
	}
	if none := HarnessFacts(context.Background(), w.sess, w.p, false, "docker"); len(none.Harnesses) != 0 {
		t.Errorf("not a harness: %+v", none)
	}
}

// A harness whose unit is not written is missing; a box with one harness says one block.
func TestHarnessFactsSayAMissingUnit(t *testing.T) {
	w := newDoctorWorld(t)
	w.twoHarnesses(`{}`)
	w.remove("etc/systemd/system/abox-claude-code.service")
	st := HarnessFacts(context.Background(), w.sess, w.p, false, "claude-code")
	if len(st.Harnesses) != 1 || st.Harnesses[0].Service.State != "missing" || st.Harnesses[0].Credential != nil {
		t.Errorf("a missing unit, no model: %+v", st.Harnesses)
	}
	w.writeManifest(`,"extensions":{"opencode":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("opencode"))) + `}`)
	if st := HarnessFacts(context.Background(), w.sess, w.p, false, ""); len(st.Harnesses) != 1 || st.Harnesses[0].ID != "opencode" {
		t.Errorf("one harness: %+v", st.Harnesses)
	}
}

// The doctor's rows say the harness they are about (Check.Harness): the default's files and server, the other
// harness's unit, models and isolation, a harness's extension row; the box's own rows say none.
func TestTheDoctorsRowsSayTheirHarness(t *testing.T) {
	w := newDoctorWorld(t)
	w.twoHarnesses(`{}`)
	w.newDoctor()
	checks := w.d.Run().Checks
	if w.d.about != "" {
		t.Errorf("the doctor ends about %q", w.d.about)
	}
	checks = append(checks, w.checkup(func(d *Doctor) { d.checkDeclared() }).Checks...)
	by := map[string][]string{}
	for _, c := range checks {
		if !slices.Contains(by[c.Name], c.Harness) {
			by[c.Name] = append(by[c.Name], c.Harness)
		}
	}
	for name, want := range map[string]string{
		"OpenCode": "opencode", "OpenCode config": "opencode", "OpenCode drift": "opencode", "opencode isolation": "opencode",
		"claude-code harness": "claude-code", "Claude": "claude-code", "claude-code model": "claude-code",
		"claude-code isolation": "claude-code", "extension claude-code": "claude-code", "extension opencode": "opencode",
		"provider deepseek": "", "telemetry": "", "deployed config": "", "skills store": "",
	} {
		got, ok := by[name]
		if !ok {
			t.Errorf("no %q row in %s", name, showChecks(checks))
			continue
		}
		if !slices.Equal(got, []string{want}) {
			t.Errorf("%s: harness %q, want %q", name, got, want)
		}
	}
}
