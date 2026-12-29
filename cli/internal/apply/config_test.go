package apply

import (
	"encoding/json"
	"errors"
	"io"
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

// Only the two header lines differ from the recording.
func TestTheDryRunsDiffIsTheRecorded(t *testing.T) {
	deployed := section(golden(t, "apply/snap-unchanged.txt"), "config.json")
	w := newWorld(t, deployed)
	doc, err := box.ParseDoc([]byte(strings.ReplaceAll(deployed, "<ROOT>", w.root)))
	if err != nil {
		t.Fatal(err)
	}
	if !box.EditConfig(doc).SetModel("deepseek/deepseek-pro") {
		t.Fatal("not edited")
	}
	repo := box.NewObject()
	for _, kv := range []struct {
		k string
		v any
	}{{"slug", "o/r"}, {"base", "main"}, {"setup", []any{}}, {"test", []any{}}, {"timeout_min", 60}, {"enabled", true}} {
		repo.Set(kv.k, kv.v)
	}
	doc.(*box.Object).Set("repos", []any{repo})
	source := filepath.Join(w.root, "admin.json")
	if err := os.WriteFile(source, box.Format(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(source)
	w.b.diffSummary(source, data, nil)
	want := casePart(golden(t, "apply/dry-run-diff.txt"), "stdout")
	want = strings.TrimPrefix(want, "   dry run: nothing will be changed\n")
	want = strings.NewReplacer("    @@ -33,6 +33,18 @@\n", "    @@ -33,6 +33,15 @@\n", "    +      \"dev\": null,\n", "",
		"    +      \"health\": null,\n", "", "    +      \"ports\": {},\n", "").Replace(want)
	got := w.norm(w.out.String())
	strip := func(s string) string {
		var out []string
		for _, l := range strings.Split(s, "\n") {
			if strings.HasPrefix(l, "    --- ") || strings.HasPrefix(l, "    +++ ") {
				continue
			}
			out = append(out, l)
		}
		return strings.Join(out, "\n")
	}
	const fixed = "   opencode's configuration would change (<ROOT>/etc/abox/opencode):\n"
	if !strings.Contains(got, fixed) || !strings.Contains(want, fixed) || strip(got[:strings.Index(got, fixed)]) != strip(want[:strings.Index(want, fixed)]) {
		t.Errorf("dry run:\n%s", lineDiff(strip(want), strip(got)))
	}
	if tail := got[strings.Index(got, fixed)+len(fixed):]; !strings.Contains(tail, "    add opencode.jsonc\n") || strings.Contains(tail, "service") {
		t.Errorf("the plan's harness lines:\n%s", tail)
	}
	if !strings.Contains(got, "    --- <ROOT>/etc/abox/config.json\n    +++ <ROOT>/admin.json\n") {
		t.Errorf("headers: %s", got)
	}
}

func TestUnifiedDiff(t *testing.T) {
	a := strings.Split("1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20", " ")
	b := append([]string(nil), a...)
	b[1] = "two"
	b[18] = "nineteen"
	got := strings.Join(UnifiedDiff("a", "b", a, b), "\n")
	want := "--- a\n+++ b\n@@ -1,5 +1,5 @@\n 1\n-2\n+two\n 3\n 4\n 5\n@@ -16,5 +16,5 @@\n 16\n 17\n 18\n-19\n+nineteen\n 20"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if UnifiedDiff("a", "b", a, a) != nil {
		t.Error("equal texts have a diff")
	}
	if got := strings.Join(UnifiedDiff("a", "b", nil, []string{"x"}), "\n"); got != "--- a\n+++ b\n@@ -0,0 +1 @@\n+x" {
		t.Errorf("%q", got)
	}
}

func TestADryRunWritesNothing(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "provider_deepseek")
	f := &systest.FakeRunner{}
	f.RealRender() // the plan asks the harness's render: it writes nothing
	w.b.S.Runner = f
	source := filepath.Join(w.root, "admin.json")
	data, _ := os.ReadFile(w.b.P.ConfigDeployed)
	if err := os.WriteFile(source, []byte(strings.Replace(string(data), `"default": "deepseek/deepseek-flash"`, `"default": "deepseek/deepseek-pro"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot := func() map[string]string {
		out := map[string]string{}
		_ = filepath.Walk(w.root, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				b, _ := os.ReadFile(p)
				out[p] = info.Mode().String() + string(b)
			}
			return nil
		})
		return out
	}
	before := snapshot()
	w.b.S.FS = systest.ReadOnly(w.b.S.FS)
	if err := w.b.Apply(source, true); err != nil {
		t.Fatal(err)
	}
	after := snapshot()
	if len(before) != len(after) {
		t.Errorf("files: %d before, %d after", len(before), len(after))
	}
	for p, v := range before {
		if after[p] != v {
			t.Errorf("%s changed", p)
		}
	}
	for _, c := range f.Calls() {
		if !strings.Contains(c, " export render ") && !strings.Contains(c, " exports - ") {
			t.Errorf("ran %v", c)
		}
	}
	if !strings.Contains(w.out.String(), "   dry run: nothing will be changed\n   differences to deploy:\n") {
		t.Errorf("%s", w.out.String())
	}
}

func TestTheDryRunSaysALayoutOnlyChange(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"))
	data, _ := os.ReadFile(w.b.P.ConfigDeployed)
	source := filepath.Join(w.root, "admin.json")
	if err := os.WriteFile(source, append(data, ' ', '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	w.b.diffSummary(source, append(data, ' ', '\n'), nil)
	if got := w.out.String(); !strings.HasPrefix(got, "   the deployed config differs only in its layout. The values are the same\n") ||
		strings.Contains(got, "differences to deploy") {
		t.Errorf("%s", got)
	}
	// only what agentd reads (AgentdKeys) counts: layout or an unread key leaves its input
	c, _ := ext.CoreOfUnit(ext.CoreUnitsFor(serverUnit, ocInputs), agentUnit)
	input := func() string { return w.b.CoreInputs(c)[ext.InputConfigAgentd] }
	before := input()
	if err := os.WriteFile(w.b.P.ConfigDeployed, append(data, ' ', '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if after := input(); after != before {
		t.Errorf("agentd's configuration input follows the layout")
	}
	added := strings.Replace(string(data), `"schema_version"`, `"x": 1, "schema_version"`, 1)
	if err := os.WriteFile(w.b.P.ConfigDeployed, []byte(added), 0o644); err != nil {
		t.Fatal(err)
	}
	if input() != before {
		t.Errorf("a key agentd does not read changes its input")
	}
	for _, runs := range []string{"3", "4"} {
		changed := strings.Replace(string(data), `"max_fix_loops"`, `"max_parallel_runs": `+runs+`, "max_fix_loops"`, 1)
		if err := os.WriteFile(w.b.P.ConfigDeployed, []byte(changed), 0o644); err != nil {
			t.Fatal(err)
		}
		after := input()
		if after == before {
			t.Errorf("limits.max_parallel_runs %s does not change agentd's input", runs)
		}
		before = after
	}
}

type countingFS struct {
	sys.FS
	path  string
	reads int
}

func (c *countingFS) ReadFile(p string) ([]byte, error) {
	if p == c.path {
		c.reads++
	}
	return c.FS.ReadFile(p)
}

// what is validated is what is deployed: an edit saved mid-apply cannot mix two configurations
func TestApplyReadsTheAdminConfigOnce(t *testing.T) {
	w, _ := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	if err := os.MkdirAll(filepath.Join(w.b.P.Tree, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(w.root, "admin.json")
	data, _ := os.ReadFile(w.b.P.ConfigDeployed)
	if err := os.WriteFile(source, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(w.b.Src, "lib"), 0o755); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	c := &countingFS{FS: w.b.S.FS, path: source}
	w.b.S.FS = c
	w.b.Store.FS = c
	w.b.Cat.FS = c
	_ = w.b.Apply(source, false)
	if c.reads != 1 {
		t.Errorf("the admin config was read %d times", c.reads)
	}
}

// waits with the default timeout: 0 gives up at once
func TestApplyWaitsForTheRestartedServer(t *testing.T) {
	w, f := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	for _, u := range []string{"abox-opencode.service", "abox-agentd.service"} {
		if err := os.WriteFile(filepath.Join(w.b.P.Systemd, u), []byte("old unit\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"systemctl", "rsync", "chmod", "bash", filepath.Join(w.b.P.Tree, "runner", "node_modules", ".bin", "tsx")} {
		f.On(tool)
	}
	w.env["PATH"] = os.Getenv("PATH")
	w.env["ABOX_TEST_SERVER_LIVE"] = "1"
	w.b.S.Net.(*systest.FakeNet).FreeErr = errors.New("in use")
	waits := 0
	sleep = func(time.Duration) { waits++ }
	defer func() { sleep = time.Sleep }()
	source := filepath.Join(w.root, "admin.json")
	data, _ := os.ReadFile(w.b.P.ConfigDeployed)
	if err := os.WriteFile(source, []byte(strings.Replace(string(data), `"default": "deepseek/deepseek-flash"`, `"default": "deepseek/deepseek-pro"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	err := w.b.Apply(source, false)
	if !strings.Contains(w.out.String(), "abox-opencode.service restarted") {
		t.Logf("apply: %v\nstderr: %s", err, w.err.String())
		t.Fatalf("the server was not restarted: %s %s", w.out.String(), w.err.String())
	}
	if strings.Contains(w.err.String(), "is not listening") {
		t.Errorf("a server that listens was reported as not listening: %s", w.err.String())
	}
}

// failingWorld: a box whose server and agentd run with old units, and a configuration source whose model differs from
// the deployed one, so an apply restarts both.
func failingWorld(t *testing.T) (*world, *systest.FakeRunner, string) {
	w, f := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	for _, u := range []string{"abox-opencode.service", "abox-agentd.service"} {
		if err := os.WriteFile(filepath.Join(w.b.P.Systemd, u), []byte("old unit\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"systemctl", "rsync", "chmod", "bash", filepath.Join(w.b.P.Tree, "runner", "node_modules", ".bin", "tsx")} {
		f.On(tool)
	}
	w.env["PATH"] = os.Getenv("PATH")
	w.env["ABOX_TEST_SERVER_LIVE"] = "1"
	w.b.S.Net.(*systest.FakeNet).FreeErr = errors.New("in use")
	sleep = func(time.Duration) {}
	t.Cleanup(func() { sleep = time.Sleep })
	source := filepath.Join(w.root, "admin.json")
	data, _ := os.ReadFile(w.b.P.ConfigDeployed)
	if err := os.WriteFile(source, []byte(strings.Replace(string(data), `"default": "deepseek/deepseek-flash"`, `"default": "deepseek/deepseek-pro"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	return w, f, source
}

// memoryFails: the extensions' step with one unrelated extension that keeps failing (ExtensionsFailed).
func memoryFails(*box.Config) error {
	return &ExtensionsFailed{Failures: []ExtensionFailure{{ID: "memory", Err: errors.New("GET /health did not answer within 900 seconds")}}}
}

// A step that fails before the core settles (the active harness's failure, one under an upgrade: a plain error) owes
// the units' actions on their records; the next apply does them and clears them, though an unrelated extension fails
// in its own step.
func TestAFailedApplyLeavesItsRestartsToTheNext(t *testing.T) {
	w, f, source := failingWorld(t)
	w.b.Extensions = func(*box.Config) error { return errors.New("extension opencode: the up hook failed") }
	if err := w.b.Apply(source, false); err == nil {
		t.Fatal("the failing step was not said")
	}
	if server, agentd := coreRecord(t, w, serverUnit), coreRecord(t, w, agentUnit); server.Owed != ext.OweRestart || agentd.Owed != ext.OweReload {
		t.Fatalf("owed: the server %+v, agentd %+v", server, agentd)
	}
	if got := f.Calls(); slices.Contains(got, "systemctl restart "+agentUnit) || slices.Contains(got, "systemctl restart "+serverUnit) {
		t.Fatal("restarted although the apply failed")
	}
	w.out.Reset()
	mark := len(f.Calls())
	w.b.Extensions = memoryFails
	if err := w.b.Apply(source, false); err == nil || !strings.Contains(err.Error(), "extension memory: ") {
		t.Fatalf("the unrelated failure was not said: %v %s", err, w.err.String())
	}
	if got := restarts(f.Calls()[mark:]); !slices.Equal(got, []string{"restart " + serverUnit, "restart " + agentUnit}) {
		t.Errorf("the owed restarts: %v\n%s", got, w.out.String())
	}
	if !strings.Contains(w.out.String(), "restarting the services that an earlier failed apply left on the old configuration") {
		t.Errorf("%s", w.out.String())
	}
	for _, u := range []string{serverUnit, agentUnit} {
		if rec := coreRecord(t, w, u); rec.Owed != "" || rec.Inputs == nil {
			t.Errorf("%s's record stayed owed: %+v", u, rec)
		}
	}
	mark = len(f.Calls())
	w.b.Extensions = nil
	if err := w.b.Apply(source, false); err != nil || len(restarts(f.Calls()[mark:])) != 0 {
		t.Errorf("a settled box restarted (%v): %v", err, restarts(f.Calls()[mark:]))
	}
}

// An unrelated extension that keeps failing never holds the core: each apply settles the core's units for its own
// configuration (restarted now, nothing owed) and fails naming the extension and its way out.
func TestAnExtensionFailingTwiceStillSettlesTheCore(t *testing.T) {
	w, f, source := failingWorld(t)
	w.b.Extensions = memoryFails
	deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
	// the first apply changes agentd's unit too (a restart); the second only the model (a reload)
	want := [][]string{{"restart " + serverUnit, "restart " + agentUnit}, {"restart " + serverUnit, "reload " + agentUnit}}
	for i, model := range []string{"deepseek/deepseek-pro", "deepseek/deepseek-flash"} {
		if i == 1 {
			// the second apply goes back to the first model
			if err := os.WriteFile(source, deployed, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		mark := len(f.Calls())
		err := w.b.Apply(source, false)
		var failed *ExtensionsFailed
		if !errors.As(err, &failed) || !strings.Contains(err.Error(), "Run sudo abox ext status memory to see why, or sudo abox ext remove memory to remove it.") {
			t.Fatalf("apply %d: %v", i+1, err)
		}
		if got := restarts(f.Calls()[mark:]); !slices.Equal(got, want[i]) {
			t.Errorf("apply %d's restarts: %v\n%s", i+1, got, w.out.String())
		}
		for _, u := range []string{serverUnit, agentUnit} {
			if rec := coreRecord(t, w, u); rec.Owed != "" || rec.Inputs == nil {
				t.Errorf("apply %d: %s's record is owed: %+v", i+1, u, rec)
			}
		}
		if now, _ := os.ReadFile(w.b.P.ConfigDeployed); !strings.Contains(string(now), model) {
			t.Errorf("apply %d deployed no %s", i+1, model)
		}
	}
}

// A candidate the smoke refuses fails before the swap: live folder unchanged, nothing written, no backup.
func TestASmokeRefusedCandidateFailsBeforeTheSwap(t *testing.T) {
	w, _ := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	f := &systest.FakeRunner{}
	var asked []byte
	f.RealExports()
	f.OnCmd(func(c sys.Cmd) bool { return len(c.Args) >= 3 && c.Args[1] == "export" && c.Args[2] == "smoke" }).
		Responds(func(c sys.Cmd) sys.Result {
			asked, _ = io.ReadAll(c.Stdin)
			return sys.Result{Stdout: []byte(`{"result":{"problems":["opencode.jsonc: refused by the smoke"],"notes":[]}}`)}
		})
	f.On("env")
	f.RealRender()
	w.b.S.Runner = f
	dir := ocDir(w.b)
	live := map[string]string{"opencode.jsonc": "{\"previous\": true}\n", "AGENTS.md": "old rules\n"}
	for rel, body := range live {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o444); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err == nil {
		t.Fatal("the refused candidate was accepted")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != len(live) {
		t.Errorf("the live folder changed: %v", entries)
	}
	for rel, body := range live {
		if data, _ := os.ReadFile(filepath.Join(dir, rel)); string(data) != body {
			t.Errorf("%s was swapped: %q", rel, data)
		}
	}
	if !strings.Contains(w.err.String(), "opencode.jsonc: refused by the smoke") {
		t.Errorf("the smoke's problems were not said: %s", w.err.String())
	}
	var req struct {
		Files     map[string]string `json:"files"`
		ConfigDir string            `json:"config_dir"`
	}
	if err := json.Unmarshal(asked, &req); err != nil || req.ConfigDir != dir || !strings.Contains(req.Files["opencode.jsonc"], "\"share\": \"disabled\"") {
		t.Errorf("the smoke's request: %v %s", err, asked)
	}
}

func (b *Box) diffSummary(source string, src []byte, layer *AdminSet) {
	p := &Plan{Source: source, BaseDigest: digestOf(src)}
	b.buildPlan(p, src, layer, nil, nil)
	b.PrintPlan(p)
}

// The render, plan and smoke run before anything is deployed: a refused candidate leaves config.json, the harness's
// folder and agentd as they were (no restart, reload or owed restart).
func TestASmokeRefusalDeploysNothing(t *testing.T) {
	w, _ := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	f := &systest.FakeRunner{}
	for _, u := range []string{"abox-opencode.service", "abox-agentd.service"} {
		if err := os.WriteFile(filepath.Join(w.b.P.Systemd, u), []byte("old unit\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.OnCmd(func(c sys.Cmd) bool { return len(c.Args) >= 3 && c.Args[1] == "export" && c.Args[2] == "smoke" }).
		Responds(func(sys.Cmd) sys.Result {
			return sys.Result{Stdout: []byte(`{"result":{"problems":["opencode.jsonc: refused by the smoke"],"notes":[]}}`)}
		})
	f.On("env")
	f.RealRender()
	f.On("systemctl")
	w.b.S.Runner = f
	source := filepath.Join(w.root, "admin.json")
	deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
	if err := os.WriteFile(source, []byte(strings.Replace(string(deployed), `"default": "deepseek/deepseek-flash"`, `"default": "deepseek/deepseek-pro"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := w.b.Apply(source, false); err == nil || !strings.Contains(err.Error(), "nothing was deployed") {
		t.Fatalf("the refused candidate: %v", err)
	}
	if now, _ := os.ReadFile(w.b.P.ConfigDeployed); string(now) != string(deployed) {
		t.Error("config.json was deployed")
	}
	if _, err := os.Stat(ocDir(w.b)); err == nil {
		t.Error("the harness's folder was written")
	}
	for _, c := range f.Calls() {
		if strings.Contains(c, "systemctl") && (strings.Contains(c, "restart") || strings.Contains(c, "reload")) {
			t.Errorf("a unit was touched: %s", c)
		}
	}
	for _, u := range []string{serverUnit, agentUnit} {
		if rec := coreRecord(t, w, u); rec.Owed != "" {
			t.Errorf("%s owed %q", u, rec.Owed)
		}
	}
}
