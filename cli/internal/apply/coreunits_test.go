package apply

import (
	"github.com/taseenb/abox/cli/internal/sys"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// The core's units on the model: each input kind changed alone, and what each unit does.

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func coreRecord(t *testing.T, w *world, unit string) ext.CoreUnitRecord {
	t.Helper()
	in, err := w.b.Instance.Read()
	if err != nil {
		t.Fatal(err)
	}
	units, err := ext.CoreUnitsOf(in)
	if err != nil {
		t.Fatal(err)
	}
	return units[unit]
}

func provide(t *testing.T, w *world, slug, id string) {
	t.Helper()
	writeFile(t, filepath.Join(w.b.P.Root+ext.SvcRoot, slug, id+".sock"), "")
}

// coreWorld: a box with the core's three units (web socket-activated), each loading a credential, an OpenCode folder
// and a capacity, recorded as started. rules precede the fake systemctl's (first match answers).
func coreWorld(t *testing.T, rules ...func(*systest.FakeRunner)) (*world, *systest.FakeRunner) {
	t.Helper()
	w, f := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	for _, r := range rules {
		r(f)
	}
	f.On("systemctl")
	sealed := func(name string) string { return filepath.Join(w.b.P.Credstore, name+".cred") }
	for unit, cred := range map[string]string{serverUnit: "opencode_server_password", agentUnit: "github_token", webUnit: "web_secret"} {
		writeFile(t, filepath.Join(w.b.P.Systemd, unit), "[Service]\nLoadCredentialEncrypted="+cred+":"+sealed(cred)+"\n")
		writeFile(t, sealed(cred), "sealed "+cred+"\n")
	}
	writeFile(t, filepath.Join(w.b.P.Systemd, box.WebSocketUnit), "[Socket]\nListenStream=127.0.0.1:49381\n")
	oc := ocDir(w.b)
	writeFile(t, box.ProviderEnvFile(w.b.P), "DEEPSEEK_API_KEY provider_deepseek\n")
	for name, text := range map[string]string{"opencode.jsonc": "{}\n",
		"commands/ship.md": "ship it\n", "plugins/abox-repo-env.js": "export default {}\n", "agents/lead.md": "lead\n",
		"skills/notes/SKILL.md": "notes\n"} {
		writeFile(t, filepath.Join(oc, filepath.FromSlash(name)), text)
	}
	writeFile(t, box.CapacityFile(w.b.P), `{"slots": 2, "computed": 2, "limited_by": "cores", "override": 0}`+"\n")
	recordOCRestart(t, w.b)
	for _, c := range ext.CoreUnitsFor(serverUnit, ocInputs) {
		w.b.RecordCoreUnit(c.Unit)
	}
	return w, f
}

// actions: the core units' restart and reload calls from mark on.
func actions(f *systest.FakeRunner, mark int) []string {
	var out []string
	for _, c := range f.Calls()[mark:] {
		for _, verb := range []string{"systemctl restart ", "systemctl reload "} {
			if unit, ok := strings.CutPrefix(c, verb); ok {
				out = append(out, strings.TrimPrefix(verb, "systemctl ")+unit)
			}
		}
	}
	return out
}

func TestEachInputKindDecidesItsUnitsAction(t *testing.T) {
	const restartServer, reloadAgentd = "restart " + serverUnit, "reload " + agentUnit
	oc := func(w *world, name, text string) {
		writeFile(t, filepath.Join(ocDir(w.b), filepath.FromSlash(name)), text)
	}
	config := func(w *world, from, to string) {
		data, _ := os.ReadFile(w.b.P.ConfigDeployed)
		if !strings.Contains(string(data), from) {
			t.Fatalf("the deployed config has no %q", from)
		}
		writeFile(t, w.b.P.ConfigDeployed, strings.Replace(string(data), from, to, 1))
	}
	for _, c := range []struct {
		name   string
		change func(w *world)
		want   []string // the restarts and reloads, in order
		lines  []string // the lines the apply says
	}{
		{"nothing", func(*world) {}, nil, []string{"the units and the configuration are unchanged, so the server and daemon were not restarted"}},
		{"the harness's credential: the engine's", func(w *world) {
			writeFile(t, filepath.Join(w.b.P.Credstore, "opencode_server_password.cred"), "sealed again\n")
		}, nil, nil},
		{"opencode.jsonc", func(w *world) { oc(w, "opencode.jsonc", `{"model": "x/y"}`+"\n") },
			[]string{restartServer, reloadAgentd}, []string{"abox-opencode.service: restart (opencode.jsonc)"}},
		{"provider-env: the server's restart, agentd's reload", func(w *world) { writeFile(t, box.ProviderEnvFile(w.b.P), "ZAI_API_KEY provider_zai\n") },
			[]string{restartServer, reloadAgentd}, []string{"abox-opencode.service: restart (provider-env)", "abox-agentd.service: reload (provider-env)"}},
		{"a command", func(w *world) { oc(w, "commands/ship.md", "ship it now\n") },
			[]string{restartServer, reloadAgentd}, []string{"abox-opencode.service: restart (commands)"}},
		{"a plugin", func(w *world) { oc(w, "plugins/mine.js", "export default {}\n") },
			[]string{restartServer, reloadAgentd}, []string{"abox-opencode.service: restart (plugins)"}},
		// a provider's socket: agentd lists them at reload; the router and the web read the folder per request
		{"a provider's socket: agentd's reload alone", func(w *world) { provide(t, w, "memory-1", "hindsight") }, []string{reloadAgentd},
			[]string{"abox-agentd.service: reload (providers)"}},
		// a core contract's folder holds agentd's own socket (run-state@1's), never a provider's
		{"the core's own socket: no reload", func(w *world) { provide(t, w, "run-state-1", "core") }, nil, nil},
		{"an agent's file: read per session", func(w *world) { oc(w, "agents/lead.md", "a new lead\n") }, nil, nil},
		{"a skill: read per session", func(w *world) { oc(w, "skills/other/SKILL.md", "other\n") }, nil, nil},
		{"a limit agentd reads: a reload, the web does nothing", func(w *world) { config(w, `"max_fix_loops": 2`, `"max_fix_loops": 3`) },
			[]string{reloadAgentd}, []string{"abox-agentd.service: reload (limits.max_fix_loops)"}},
		{"a key agentd does not read", func(w *world) { config(w, `"extensions": {`, `"backup": {"scheduled": true}, "extensions": {`) }, nil, nil},
		{"the capacity", func(w *world) {
			writeFile(t, box.CapacityFile(w.b.P), `{"slots": 3, "computed": 2, "limited_by": "cores", "override": 3}`+"\n")
		}, []string{reloadAgentd}, []string{"abox-agentd.service: reload (capacity)"}},
		{"agentd's unit", func(w *world) { writeFile(t, filepath.Join(w.b.P.Systemd, agentUnit), "[Service]\nTasksMax=9\n") },
			[]string{"restart " + agentUnit}, []string{"abox-agentd.service: restart (unit, credentials)"}},
		// agentd's own socket (run-state@1's) is part of its unit
		{"agentd's socket", func(w *world) {
			writeFile(t, filepath.Join(w.b.P.Systemd, "abox-agentd.socket"), "[Socket]\nSocketMode=0600\n")
		},
			[]string{"restart " + agentUnit}, []string{"abox-agentd.service: restart (unit)"}},
		{"the web's unit", func(w *world) {
			writeFile(t, filepath.Join(w.b.P.Systemd, webUnit), "[Service]\nLoadCredentialEncrypted=web_secret:"+
				filepath.Join(w.b.P.Credstore, "web_secret.cred")+"\nMemoryMax=1G\n")
		}, []string{"restart " + webUnit}, []string{"abox-web.service: restart (unit)"}},
		{"the web's socket", func(w *world) {
			writeFile(t, filepath.Join(w.b.P.Systemd, box.WebSocketUnit), "[Socket]\nListenStream=127.0.0.1:49999\n")
		}, []string{"restart " + webUnit}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, f := coreWorld(t)
			before := w.b.CoreBefore()
			deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
			c.change(w)
			mark := len(f.Calls())
			w.out.Reset()
			w.b.SettleCore(CoreSettle{Before: before, Config: deployed})
			if got := actions(f, mark); !slices.Equal(got, c.want) {
				t.Errorf("did %q, want %q\n%s", got, c.want, w.out.String())
			}
			for _, line := range c.lines {
				if !strings.Contains(w.out.String(), "   "+line+"\n") {
					t.Errorf("not said %q:\n%s", line, w.out.String())
				}
			}
			mark = len(f.Calls())
			w.b.SettleCore(CoreSettle{Before: w.b.CoreBefore()})
			if got := actions(f, mark); got != nil {
				t.Errorf("a second decision did %q", got)
			}
		})
	}
}

// A unit's record wins over the apply's start: a change an earlier step made restarts a unit started before it; a unit
// with no record compares with the apply's start.
func TestTheRecordIsWhatAUnitStartedWith(t *testing.T) {
	w, f := coreWorld(t)
	writeFile(t, filepath.Join(w.b.P.Credstore, "github_token.cred"), "sealed again\n")
	mark := len(f.Calls())
	w.b.SettleCore(CoreSettle{Before: w.b.CoreBefore()})
	if got := actions(f, mark); !slices.Equal(got, []string{"restart " + agentUnit}) {
		t.Errorf("the record: %q", got)
	}
	writeFile(t, w.b.P.Instance, `{"schema":"abox/instance@1","schema_version":1}`+"\n")
	writeFile(t, filepath.Join(w.b.P.Credstore, "github_token.cred"), "sealed a third time\n")
	mark = len(f.Calls())
	w.b.SettleCore(CoreSettle{Before: w.b.CoreBefore()})
	if got := actions(f, mark); got != nil {
		t.Errorf("no record, nothing changed in the apply: %q", got)
	}
	if rec := coreRecord(t, w, agentUnit); rec.Inputs == nil {
		t.Error("a unit with no record is not recorded")
	}
}

// A reload systemd refuses restarts the unit once with a warning; a failed restart leaves the reload owed.
func TestARefusedReloadRestartsOnce(t *testing.T) {
	for _, c := range []struct {
		name     string
		restarts bool
		owed     string
	}{{"the restart works", true, ""}, {"the restart fails too", false, ext.OweReload}} {
		t.Run(c.name, func(t *testing.T) {
			w, f := coreWorld(t, func(f *systest.FakeRunner) {
				f.On("systemctl", "reload", agentUnit).Exits(1)
				if !c.restarts {
					f.On("systemctl", "restart", agentUnit).Exits(1)
				}
			})
			writeFile(t, box.CapacityFile(w.b.P), `{"slots": 3, "computed": 3, "limited_by": "cores", "override": 0}`+"\n")
			mark := len(f.Calls())
			w.b.SettleCore(CoreSettle{Before: w.b.CoreBefore()})
			if got := actions(f, mark); !slices.Equal(got, []string{"reload " + agentUnit, "restart " + agentUnit}) {
				t.Errorf("did %q", got)
			}
			if !strings.Contains(w.err.String(), "abox: warning: abox-agentd.service did not reload. Restarting it\n") {
				t.Errorf("warning %q", w.err.String())
			}
			if rec := coreRecord(t, w, agentUnit); rec.Owed != c.owed {
				t.Errorf("owed %q, want %q", rec.Owed, c.owed)
			}
		})
	}
}

// On update, the installer starts each core unit with the providers' sockets present (and records it), and the
// following apply starts none again. A box's first provider starts none again either: agentd is reloaded, the web and
// router read the folder; with Memory's plugin the server restarts once, followed by agentd's one reload.
func TestTheJumpStartsEachCoreUnitOnce(t *testing.T) {
	for _, c := range []struct {
		name   string
		first  bool
		plugin bool // the apply installs Memory's OpenCode plugin too
		want   []string
	}{
		{"the sockets were there before the update", false, false, nil},
		{"the box's first provider", true, false, []string{"reload " + agentUnit}},
		{"the box's first provider, with Memory's plugin", true, true, []string{"restart " + serverUnit, "reload " + agentUnit}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, f := coreWorld(t)
			if !c.first {
				provide(t, w, "memory-1", "hindsight")
			}
			for _, u := range []string{serverUnit, agentUnit, webUnit} {
				w.b.RecordCoreUnit(u)
			}
			before := w.b.CoreBefore()
			provide(t, w, "memory-1", "hindsight")
			if c.plugin {
				writeFile(t, filepath.Join(ocDir(w.b), "plugins", "hindsight.js"), "export default {}\n")
			}
			mark := len(f.Calls())
			w.b.SettleCore(CoreSettle{Before: before})
			if got := actions(f, mark); !slices.Equal(got, c.want) {
				t.Errorf("the apply after the installer did %q, want %q", got, c.want)
			}
		})
	}
}

// agentd's own socket (run-state@1's) never starts it: a stopped agentd whose unit changed is restarted, and an apply
// that changed nothing starts it, where a stopped web behind its socket is left for the socket to start.
func TestAStoppedAgentdIsStartedThoughItHasASocket(t *testing.T) {
	w, f := coreWorld(t, func(f *systest.FakeRunner) {
		f.On("systemctl", "is-active", "--quiet", agentUnit).Exits(3)
	})
	writeFile(t, filepath.Join(w.b.P.Systemd, "abox-agentd.socket"), "[Socket]\nListenStream=/run/abox-svc/run-state-1/core.sock\n")
	w.b.RecordCoreUnit(agentUnit)
	before := w.b.CoreBefore()
	writeFile(t, filepath.Join(w.b.P.Systemd, agentUnit), "[Service]\nTasksMax=9\n")
	mark := len(f.Calls())
	w.b.SettleCore(CoreSettle{Before: before})
	if got := actions(f, mark); !slices.Equal(got, []string{"restart " + agentUnit}) {
		t.Errorf("a stopped agentd whose unit changed: %q, want its restart\n%s", got, w.out.String())
	}
	mark = len(f.Calls())
	w.b.SettleCore(CoreSettle{Before: w.b.CoreBefore()})
	if calls := f.Calls()[mark:]; !slices.Contains(calls, "systemctl start "+agentUnit) {
		t.Errorf("an unchanged apply did not start a stopped agentd: %q", calls)
	}
}

// The plan says what the decision will do per unit: an agentd key reloads it, a restart owed to runs waits, agentd follows
// a restarting server.
func TestThePlanSaysWhatEachUnitWillDo(t *testing.T) {
	w, _ := coreWorld(t, checksPass)
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	for _, u := range []string{serverUnit, agentUnit, webUnit} {
		w.b.RecordCoreUnit(u)
	}
	deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
	source := filepath.Join(w.root, "admin.json")
	writeFile(t, source, strings.Replace(string(deployed), `"max_fix_loops": 2`, `"max_fix_loops": 3`, 1))
	want := []string{"abox-opencode.service: no change", "abox-agentd.service: reload (limits.max_fix_loops)",
		"abox-web.service: no change"}
	if got := unitLines(w.b.PlanFor(source)); !slices.Equal(got, want) {
		t.Errorf("the plan:\n got %q\nwant %q", got, want)
	}
	// the server's restart owed, two runs in flight: it waits; agentd's line is its own
	if err := w.b.OweServerRestart("an earlier apply"); err != nil {
		t.Fatal(err)
	}
	writeStatus(t, w, twoInFlight)
	want[0] = "abox-opencode.service: restart when 2 runs finish (owed by an earlier apply)"
	if got := unitLines(w.b.PlanFor(source)); !slices.Equal(got, want) {
		t.Errorf("owed:\n got %q\nwant %q", got, want)
	}
	// no run in flight: the server restarts, and agentd is reloaded after it whatever it reads
	writeStatus(t, w, `{"state":"idle","runs":[]}`)
	writeFile(t, source, string(deployed))
	want = []string{"abox-opencode.service: restart (owed by an earlier apply)", "abox-agentd.service: reload (abox-opencode.service restarts)",
		"abox-web.service: no change"}
	p := w.b.PlanFor(source)
	if got := unitLines(p); !slices.Equal(got, want) {
		t.Errorf("idle:\n got %q\nwant %q", got, want)
	}
	w.out.Reset()
	w.b.PrintPlan(p)
	for _, line := range want {
		if !strings.Contains(w.out.String(), "\n   "+line+"\n") {
			t.Errorf("not printed %q:\n%s", line, w.out.String())
		}
	}
}

const serverUnit = "abox-opencode.service"

var ocInputs = []string{ext.InputProviderEnv, ext.InputFile + "opencode/commands", ext.InputFile + "opencode/opencode.jsonc",
	ext.InputFile + "opencode/plugins"}

func recordOCRestart(t *testing.T, b *Box) {
	t.Helper()
	in, err := box.LoadInstance(sys.OSFS{}, b.P.Instance)
	if err != nil {
		t.Fatal(err)
	}
	if err := ext.SetHarnessRestart(in, "opencode", []string{"commands", "opencode.jsonc", "plugins"}); err != nil {
		t.Fatal(err)
	}
	data, err := in.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, b.P.Instance, string(data))
}

func ocDir(b *Box) string { return HarnessConfigDir(b.P, "opencode") }
