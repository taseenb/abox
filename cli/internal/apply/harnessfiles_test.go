package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// stubWorld: a world whose active harness is the stub harness, its render answered by a fake Node, systemd faked.
func stubWorld(t *testing.T, answer *string) (*world, *systest.FakeRunner) {
	t.Helper()
	w := newWorld(t, `{"schema_version":4}`)
	clitest.ActiveHarness(t, w.root, clitest.StubH, "abox-stubharness-agent.service")
	entry, err := os.ReadFile(filepath.Join(repo(t), "cli", "internal", "ext", "testdata", "stubharness", "stubharness", "main.ts"))
	if err != nil {
		t.Fatal(err)
	}
	w.b.Src = w.b.P.Tree
	writeAboxMCP(t, w.b.Src)
	dst := filepath.Join(w.b.P.Tree, "extensions", "stubharness", "main.ts")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, entry, 0o644); err != nil {
		t.Fatal(err)
	}
	r := &systest.FakeRunner{}
	r.RealExports()
	r.OnCmd(func(c sys.Cmd) bool { return len(c.Args) > 2 && c.Args[1] == "export" && c.Args[2] == "render" }).
		Responds(func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(`{"result":` + *answer + `}`)} })
	r.OnCmd(func(c sys.Cmd) bool { return len(c.Args) > 2 && c.Args[1] == "export" && c.Args[2] == "smoke" }).
		Prints(`{"result":{"problems":[],"notes":[]}}`)
	r.On("systemctl").Prints("")
	w.b.S.Runner = r
	return w, r
}

func convergeSettled(t *testing.T, w *world) error {
	t.Helper()
	before := w.b.CoreBefore()
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		return err
	}
	_, err := w.b.SettleCore(CoreSettle{Before: before})
	return err
}

func unitRestarts(r *systest.FakeRunner, unit string) int {
	n := 0
	for _, c := range r.Calls() {
		if strings.Contains(c, "restart "+unit) {
			n++
		}
	}
	return n
}

// A harness's render is applied: files written root's and read-only, plan lines from the difference and notes, the
// unit restarted only when bytes changed, a changed file's previous bytes backed up.
func TestTheStubHarnessRenderIsAppliedAndItsRestartFollowsTheDigest(t *testing.T) {
	answer := `{"files":{"stub.json":"{\"a\":1}\n","agents/lead.md":"lead\n"},"problems":[],"notes":["two files"]}`
	w, r := stubWorld(t, &answer)
	unit := "abox-stubharness-agent.service"
	dir := filepath.Join(w.root, "etc", "abox", "stubharness")

	if err := convergeSettled(t, w); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	for rel, want := range map[string]string{"stub.json": "{\"a\":1}\n", "agents/lead.md": "lead\n"} {
		got, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q %v", rel, got, err)
		}
		if info, _ := os.Stat(filepath.Join(dir, rel)); info == nil || info.Mode().Perm() != 0o444 {
			t.Errorf("%s: mode %v", rel, info)
		}
	}
	if !strings.Contains(w.out.String(), "stubharness: two files") {
		t.Errorf("the render's notes: %s", w.out.String())
	}
	if n := unitRestarts(r, unit); n != 1 {
		t.Errorf("restarts after the first render: %d\n%v", n, r.Calls())
	}

	if err := convergeSettled(t, w); err != nil {
		t.Fatal(err)
	}
	if n := unitRestarts(r, unit); n != 1 {
		t.Errorf("an unchanged render restarted the unit: %d", n)
	}

	answer = `{"files":{"stub.json":"{\"a\":2}\n","agents/lead.md":"lead\n"},"problems":[],"notes":[]}`
	w.b.calls = nil // the fake answers otherwise for the same request: a real render is pure
	if err := convergeSettled(t, w); err != nil {
		t.Fatal(err)
	}
	if n := unitRestarts(r, unit); n != 2 {
		t.Errorf("a changed render: restarts %d", n)
	}
	baks, _ := filepath.Glob(filepath.Join(dir, "stub.json.bak.*"))
	if len(baks) != 1 {
		t.Fatalf("backups %v", baks)
	}
	if old, _ := os.ReadFile(baks[0]); string(old) != "{\"a\":1}\n" {
		t.Errorf("the backup holds %q", old)
	}
}

// At most one backup per file, and a file the render drops takes its backup (and emptied folder) with it.
func TestHarnessFilesKeepOneBackupAndARemovedFileTakesIt(t *testing.T) {
	answer := `{"files":{"f":"0","plugins/p.js":"0"}}`
	w, _ := stubWorld(t, &answer)
	dir := filepath.Join(w.root, "etc", "abox", "stubharness")
	tick := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	w.b.S.Now = func() time.Time { tick = tick.Add(time.Second); return tick }
	for i := 1; i <= 4; i++ {
		answer = `{"files":{"f":"` + string(rune('0'+i)) + `","plugins/p.js":"` + string(rune('0'+i)) + `"}}`
		w.b.calls = nil // the fake answers otherwise for the same request: a real render is pure
		if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
			t.Fatal(err, w.err.String())
		}
	}
	if n := len(mustGlob(t, filepath.Join(dir, "f.bak.*"))); n != 1 {
		t.Errorf("%d backups kept", n)
	}
	if old, _ := os.ReadFile(mustGlob(t, filepath.Join(dir, "f.bak.*"))[0]); string(old) != "3" {
		t.Errorf("the backup holds %q, not the previous copy", old)
	}
	answer = `{"files":{"f":"4"}}`
	w.b.calls = nil
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "plugins")); err == nil {
		t.Errorf("the removed file's folder stayed: %v", mustGlob(t, filepath.Join(dir, "plugins", "*")))
	}
}

func mustGlob(t *testing.T, pattern string) []string {
	t.Helper()
	got, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// A path outside the harness's config folder is refused, nothing written, no restart: absolute, "..", through a link.
func TestAHarnessRenderOutsideItsFolderIsRefused(t *testing.T) {
	for _, c := range []struct{ name, files string }{
		{"absolute", `{"/etc/passwd":"x"}`},
		{"dotdot", `{"../config.json":"x"}`},
		{"inner dotdot", `{"a/../../x":"x"}`},
		{"empty", `{"":"x"}`},
		{"through a link", `{"out/x":"x"}`},
		{"onto a link", `{"link":"x"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			answer := `{"files":` + c.files + `,"problems":[],"notes":[]}`
			w, r := stubWorld(t, &answer)
			dir := filepath.Join(w.root, "etc", "abox", "stubharness")
			outside := t.TempDir()
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			_ = os.Symlink(outside, filepath.Join(dir, "out"))
			_ = os.Symlink(filepath.Join(outside, "target"), filepath.Join(dir, "link"))
			if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err == nil {
				t.Fatal("applied")
			}
			if entries, _ := os.ReadDir(outside); len(entries) != 0 {
				t.Errorf("written outside: %v", entries)
			}
			if _, err := os.Stat(filepath.Join(w.root, "etc", "abox", "x")); err == nil {
				t.Error("written beside the folder")
			}
			if n := unitRestarts(r, "abox-stubharness-agent.service"); n != 0 {
				t.Errorf("restarted %d", n)
			}
		})
	}
}

// The render's problems refuse the apply: nothing written, the problems said.
func TestHarnessRenderProblemsRefuseTheApply(t *testing.T) {
	answer := `{"files":{"stub.json":"x"},"problems":["models.lead: no such model"],"notes":[]}`
	w, r := stubWorld(t, &answer)
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err == nil {
		t.Fatal("applied")
	}
	if _, err := os.Stat(filepath.Join(w.root, "etc", "abox", "stubharness", "stub.json")); err == nil {
		t.Error("written")
	}
	if !strings.Contains(w.err.String(), "no such model") {
		t.Errorf("the problem was not said: %s", w.err.String())
	}
	if n := unitRestarts(r, "abox-stubharness-agent.service"); n != 0 {
		t.Errorf("restarted %d", n)
	}
}

// The request is the same for every harness: the tree, the deployed configuration's text, the render's folders.
func TestHarnessRenderRequest(t *testing.T) {
	answer := `{"files":{}}`
	w, r := stubWorld(t, &answer)
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatal(err)
	}
	var req harnessRenderRequest
	for _, c := range r.Recorded() {
		if len(c.Cmd.Args) > 2 && c.Cmd.Args[2] == "render" {
			if err := json.Unmarshal([]byte(c.Stdin.Text()), &req); err != nil {
				t.Fatal(err)
			}
		}
	}
	config, _ := os.ReadFile(w.b.P.ConfigDeployed)
	if req.Tree != w.b.Src || req.Config != string(config) || req.Paths.ConfigDir != filepath.Join(w.root, "etc", "abox", "stubharness") ||
		req.Paths.AgentsHome != w.b.Agents().Home || req.Paths.AdminDir != w.b.AdminDeployed() {
		t.Errorf("request %+v", req)
	}
}

// The render's files are the whole set: a file it does not name is removed, its emptied folder too; a restart.
func TestAHarnessFileTheRenderNoLongerNamesIsRemoved(t *testing.T) {
	answer := `{"files":{"a":"1","sub/b":"2"}}`
	w, r := stubWorld(t, &answer)
	dir := filepath.Join(w.root, "etc", "abox", "stubharness")
	if err := convergeSettled(t, w); err != nil {
		t.Fatal(err)
	}
	answer = `{"files":{"a":"1"}}`
	w.b.calls = nil // the fake answers otherwise for the same request: a real render is pure
	if err := convergeSettled(t, w); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "sub")); err == nil {
		t.Error("sub/b, or its emptied folder, stayed")
	}
	if n := unitRestarts(r, "abox-stubharness-agent.service"); n != 2 {
		t.Errorf("restarts %d; %s", n, w.out.String())
	}
}

// A home file is written only at a declared plugin configuration target inside its extension's ~/.ID (0600, same bytes
// left alone); any other is refused.
func TestHarnessHomeFilesAreDeclaredTargetsOnly(t *testing.T) {
	answer := `{"files":{}}`
	w, _ := stubWorld(t, &answer)
	home := w.b.Agents().Home
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(w.root, "etc", "abox", "stubharness")
	targets := map[string]string{".memx/agent.json": "memx", ".other/x.json": "memx"}
	r := HarnessRender{Home: map[string]string{".memx/agent.json": "{}\n"}}
	f, err := w.b.WriteHarnessFiles(dir, r, targets)
	if err != nil || !f.Differs() {
		t.Fatalf("%v %+v", err, f)
	}
	info, err := os.Stat(filepath.Join(home, ".memx", "agent.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", info, err)
	}
	if f, err := w.b.WriteHarnessFiles(dir, r, targets); err != nil || f.Differs() {
		t.Errorf("the same bytes: %v %+v", err, f)
	}
	for _, bad := range []string{".memx/undeclared.json", ".other/x.json", "../x", ".bashrc"} {
		if _, err := w.b.WriteHarnessFiles(dir, HarnessRender{Home: map[string]string{bad: "x"}}, targets); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

// provider-env is the core's: /etc/abox/provider-env, 0444, recorded, also without a render; a stale one in a harness's
// folder goes, with that folder when emptied.
func TestProviderEnvIsTheCoresAndAStaleOneGoes(t *testing.T) {
	w := newWorld(t, `{"schema_version":4}`)
	clitest.ActiveHarness(t, w.root, clitest.ReleaseHarness("claude-code"), "abox-claude-code.service")
	old := filepath.Join(w.b.P.Etc, "opencode", "provider-env")
	writeFile(t, old, "X_API_KEY provider_x\n")
	if err := w.b.Record(func(in *box.Instance) error { in.AddFile(old, "file", ""); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	info, err := os.Stat(box.ProviderEnvFile(w.b.P))
	if err != nil || info.Mode().Perm() != 0o444 {
		t.Fatalf("provider-env: %v %v", info, err)
	}
	if _, err := os.Stat(filepath.Dir(old)); !os.IsNotExist(err) {
		t.Errorf("the old folder is left: %v", err)
	}
	in, _ := box.LoadInstance(w.b.S.FS, w.b.P.Instance)
	var recorded []string
	for _, f := range in.Files {
		recorded = append(recorded, f.Path)
	}
	if !slices.Contains(recorded, box.ProviderEnvFile(w.b.P)) || slices.Contains(recorded, old) {
		t.Errorf("the records: %v", recorded)
	}
}

// A file the render drops leaves the instance manifest too, so the doctor's drift check stays clean.
func TestAPrunedHarnessFileLeavesTheInstanceManifest(t *testing.T) {
	answer := `{"files":{"a":"1","agents/foo.md":"foo\n"}}`
	w, _ := stubWorld(t, &answer)
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatal(err)
	}
	answer = `{"files":{"a":"1"}}`
	w.b.calls = nil
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatal(err)
	}
	in, err := box.LoadInstance(w.b.S.FS, w.b.P.Instance)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range in.Files {
		if _, err := os.Lstat(f.Path); err != nil {
			t.Errorf("recorded but missing: %s", f.Path)
		}
		found = found || strings.HasSuffix(f.Path, "/stubharness/a")
	}
	if !found {
		t.Error("the kept file is not recorded")
	}
}

// The render reads config/roles and config/agents outside its folder; a change there re-asks the render in-process.
func TestARolesChangeAsksTheRenderAgain(t *testing.T) {
	answer := `{"files":{"a":"1"}}`
	w, r := stubWorld(t, &answer)
	role := filepath.Join(w.b.Src, "config", "roles", "lead.md")
	asks := func() int {
		n := 0
		for _, c := range r.Calls() {
			if strings.Contains(c, " export render ") {
				n++
			}
		}
		return n
	}
	for i, body := range []string{"one\n", "one\n", "two\n"} {
		if err := os.MkdirAll(filepath.Dir(role), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(role, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := w.b.harnessRender(w.b.P.ConfigDeployed, nil); err != nil {
			t.Fatal(err)
		}
		if want := map[int]int{0: 1, 1: 1, 2: 2}[i]; asks() != want {
			t.Fatalf("render %d: asked %d times, want %d", i, asks(), want)
		}
	}
}

// Another release harness's config folder with recorded files goes, with its records (after a change of harness); the box's
// own harness's folder stays.
func TestAnotherHarnessesRenderedFolderGoes(t *testing.T) {
	w := newWorld(t, `{"schema_version":4}`)
	clitest.ActiveHarness(t, w.root, clitest.ReleaseHarness("claude-code"), "abox-claude-code.service")
	old := filepath.Join(HarnessConfigDir(w.b.P, "opencode"), "opencode.jsonc")
	writeFile(t, old, "{}\n")
	writeFile(t, old+".bak.20261202T120636Z", "{}\n")
	mine := filepath.Join(HarnessConfigDir(w.b.P, "claude-code"), "kept.json")
	writeFile(t, mine, "{}\n")
	if err := w.b.Record(func(in *box.Instance) error { in.AddFile(old, "file", ""); in.AddFile(mine, "file", ""); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := w.b.dropOtherHarnessFolders(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(old)); !os.IsNotExist(err) {
		t.Errorf("the other harness's folder is left: %v", err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Errorf("the box's harness's folder went: %v", err)
	}
	in, _ := box.LoadInstance(w.b.S.FS, w.b.P.Instance)
	var recorded []string
	for _, f := range in.Files {
		recorded = append(recorded, f.Path)
	}
	if slices.Contains(recorded, old) || !slices.Contains(recorded, mine) {
		t.Errorf("the records: %v", recorded)
	}
}
