package config_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

type world struct {
	t    *testing.T
	root string
	home string
	src  string
	h    *clitest.Harness
	// ownIDs gives the admin this process's uid and gid (a root test may then chown the admin's files)
	ownIDs bool
}

func newWorld(t *testing.T) *world {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	clitest.WithHarness(t, root, "opencode")
	w := &world{t: t, root: root, home: filepath.Join(root, "home", "tester")}
	w.src = filepath.Join(w.home, ".abox", "config.json")
	admin := fixture(t, "admin.json", root)
	w.write(w.src, admin, 0o600)
	w.write(filepath.Join(root, "etc", "abox", "config.json"), admin, 0o644)
	w.write(filepath.Join(root, "etc", "credstore.encrypted", "abox-provider-deepseek.cred"), []byte("sealed"), 0o600)
	w.reset(map[string]string{})
	return w
}

func (w *world) reset(vars map[string]string) {
	// the render is the repository's opencode extension's, run for real (ABOX_SRC: the release tree it reads)
	repo, _ := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	env := map[string]string{"ABOX_ROOT": w.root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester", "PATH": "/usr/bin:/bin", "ABOX_SRC": repo}
	for k, v := range vars {
		env[k] = v
	}
	w.h = clitest.New(env)
	uid, gid := "1000", "1000"
	if w.ownIDs {
		uid, gid = strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())
	}
	w.h.Runner.On("getent", "passwd", "tester").Prints("tester:x:" + uid + ":" + gid + "::" + w.home + ":/bin/bash\n")
	w.h.Runner.On("getent", "group", gid).Prints("tester:x:" + gid + ":\n")
	w.h.Runner.On(filepath.Join(w.root, "opt", "abox", "runner", "node_modules", ".bin", "tsx"))
}

func (w *world) write(path string, data []byte, mode os.FileMode) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		w.t.Fatal(err)
	}
}

var goTemp = regexp.MustCompile(`/[^ ]*abox-config-validate-[0-9]+/opencode\.jsonc`)

// run's output has the root as <ROOT> and the render check's temp file as <TMP>.
func (w *world) run(args ...string) (int, string, string) {
	w.t.Helper()
	code := w.h.Run(registry(), args...)
	norm := func(s string) string {
		return goTemp.ReplaceAllString(strings.ReplaceAll(s, w.root, "<ROOT>"), "<TMP>")
	}
	return code, norm(w.h.Out.String()), norm(w.h.Err.String())
}

func (w *world) args(t *testing.T, recorded string) []string {
	t.Helper()
	out := []string{}
	for _, a := range strings.Fields(recorded) {
		a = strings.ReplaceAll(a, "<ROOT>", w.root)
		a = strings.ReplaceAll(a, "<OUT>/fixtures/config", filepath.Join(w.root, "fixtures"))
		out = append(out, a)
	}
	return out
}

func (w *world) fixtures(names ...string) {
	for _, n := range names {
		w.write(filepath.Join(w.root, "fixtures", n), fixture(w.t, n, w.root), 0o644)
	}
}

func TestShowAndValidateSayTheirRecordings(t *testing.T) {
	for _, c := range []struct {
		golden string
		setup  func(w *world)
	}{
		{"config/show", nil},
		{"config/show-deployed", nil},
		{"config/show-file", func(w *world) { w.write(filepath.Join(w.root, "other.json"), []byte("{\"x\": 1}\n"), 0o644) }},
		{"config/show-file-missing", nil},
		{"config/show-missing", func(w *world) { _ = os.Remove(w.src) }},
		{"config/show-deployed-missing", func(w *world) { _ = os.Remove(filepath.Join(w.root, "etc", "abox", "config.json")) }},
		{"config/show-nokey-warning", func(w *world) {
			deployed := strings.Replace(string(fixture(w.t, "admin.json", w.root)), `"default": "deepseek/deepseek-flash"`, `"default": "nokey/m"`, 1)
			w.write(filepath.Join(w.root, "etc", "abox", "config.json"), []byte(deployed), 0o644)
		}},
		{"config/validate", nil},
		{"config/validate-no-render", nil},
		{"config/validate-file", func(w *world) { w.write(filepath.Join(w.root, "good.json"), fixture(w.t, "admin.json", w.root), 0o644) }},
		{"config/validate-missing", func(w *world) { _ = os.Remove(w.src) }},
		{"config/validate-nofile", nil},
		{"config/validate-broken", func(w *world) { w.fixtures("broken.json") }},
		{"config/validate-unknown-key", func(w *world) { w.fixtures("unknown-key.json") }},
		{"config/validate-many", func(w *world) { w.fixtures("many.json") }},
		{"config/validate-bad-model", func(w *world) { w.fixtures("bad-model.json") }},
		{"config/validate-render-baseurl", nil},
		{"config/validate-render-refused", func(w *world) {
			// the harness's smoke refuses the candidate: its lines are said
			w.h.Runner = &systest.FakeRunner{}
			w.h.Env.Runner = w.h.Runner
			w.h.Runner.OnCmd(func(c sys.Cmd) bool { return len(c.Args) >= 3 && c.Args[1] == "export" && c.Args[2] == "smoke" }).
				Prints(`{"result":{"problems":["` + w.root + `/etc/abox/opencode/opencode.jsonc: OpenCode v2 schema validation failed",` +
					`"  providers.deepseek.models.flash.name: must be string"],"notes":[]}}`)
			w.h.Runner.RealRender()
			w.h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + w.home + ":/bin/bash\n")
			w.h.Runner.On("getent", "group", "1000").Prints("tester:x:1000:\n")
		}},
	} {
		t.Run(c.golden, func(t *testing.T) {
			w := newWorld(t)
			if c.setup != nil {
				c.setup(w)
			}
			want := clitest.LoadBoxCase(t, c.golden)
			code, out, errOut := w.run(w.args(t, want.Args)...)
			clitest.CheckBoxCase(t, c.golden, clitest.BoxCase{Exit: code, Stdout: out, Stderr: errOut})
		})
	}
}

// The render check asks the harness's smoke (not its binary) about the rendered files where they would go.
func TestValidateAsksTheHarnesssSmoke(t *testing.T) {
	w := newWorld(t)
	if code, _, errOut := w.run("config", "validate"); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var smoke *systest.FakeCall
	for _, c := range w.h.Runner.Recorded() {
		if len(c.Cmd.Args) >= 3 && c.Cmd.Args[2] == "smoke" {
			smoke = &c
		}
	}
	if smoke == nil {
		t.Fatalf("no smoke: %q", w.h.Runner.Calls())
	}
	var req struct {
		Files     map[string]string `json:"files"`
		ConfigDir string            `json:"config_dir"`
		Load      bool              `json:"load"`
	}
	if err := json.Unmarshal([]byte(smoke.Stdin.Text()), &req); err != nil || req.Load || req.Files["opencode.jsonc"] == "" ||
		req.ConfigDir != filepath.Join(w.root, "etc", "abox", "opencode") {
		t.Errorf("the smoke's request: %v %+v", err, req.ConfigDir)
	}
}

func TestValidateAndShowRefusals(t *testing.T) {
	for _, args := range [][]string{{"config", "validate", "--bogus"}, {"config", "validate", "--file"}, {"config", "show", "--bogus"}, {"config", "show", "--file"}, {"config", "show", "x"}} {
		w := newWorld(t)
		if code, out, errOut := w.run(args...); code != 2 || out != "" || errOut == "" {
			t.Errorf("%v: exit %d stdout %q stderr %q", args, code, out, errOut)
		}
	}
	w := newWorld(t)
	w.fixtures("not-object.json", "repos-string.json", "two-docs.json")
	for name, want := range map[string]string{
		"not-object.json":   "  config root must be an object\n",
		"repos-string.json": "  repos: must be an array (it may be empty)\n",
	} {
		file := filepath.Join(w.root, "fixtures", name)
		w.reset(map[string]string{})
		if code, _, errOut := w.run("config", "validate", "--file", file); code != 1 || errOut != "<ROOT>/fixtures/"+name+": schema 4 validation failed\n"+want {
			t.Errorf("%s: exit %d %q", name, code, errOut)
		}
	}
	w.reset(map[string]string{})
	if code, _, errOut := w.run("config", "validate", "--file", filepath.Join(w.root, "fixtures", "two-docs.json")); code != 1 || errOut != "<ROOT>/fixtures/two-docs.json: invalid JSON\n" {
		t.Errorf("two documents: exit %d %q", code, errOut)
	}
}

func TestValidateJSON(t *testing.T) {
	w := newWorld(t)
	code, out, _ := w.run("config", "validate", "--json")
	var got map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &got) != nil || got["file"] != "<ROOT>/home/tester/.abox/config.json" || got["valid"] != true || got["rendered"] != true {
		t.Errorf("exit %d %q", code, out)
	}
	w.reset(map[string]string{})
	code, out, _ = w.run("config", "validate", "--no-render", "--json")
	if code != 0 || !strings.Contains(out, `"rendered":false`) || strings.Count(out, "\n") != 1 {
		t.Errorf("--no-render: exit %d %q", code, out)
	}
	w.fixtures("repos-string.json", "two-docs.json")
	for name, want := range map[string]string{
		"repos-string.json": `"problems":[{"path":"repos","message":"must be an array (it may be empty)"}]`,
		"two-docs.json":     `"problems":[{"path":"","message":"invalid JSON"}]`,
	} {
		w.reset(map[string]string{})
		code, out, errOut := w.run("config", "validate", "--file", filepath.Join(w.root, "fixtures", name), "--json")
		if code != 1 || errOut != "" || !strings.Contains(out, `"valid":false`) || !strings.Contains(out, want) {
			t.Errorf("%s: exit %d %q %q", name, code, out, errOut)
		}
	}
}

func TestEditRunsTheEditorOfTheEnvironment(t *testing.T) {
	stubs := t.TempDir()
	if err := os.WriteFile(filepath.Join(stubs, "sensible-editor"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		vars   map[string]string
		editor string
	}{
		{map[string]string{"EDITOR": "ed-stub"}, "ed-stub"},
		{map[string]string{"VISUAL": "vis", "EDITOR": "/nonexistent"}, "vis"},
		{map[string]string{"PATH": stubs + ":/usr/bin"}, "sensible-editor"},
		{map[string]string{"PATH": "/nonexistent"}, "vi"},
	} {
		w := newWorld(t)
		w.reset(c.vars)
		w.h.Runner.On(c.editor)
		code, out, errOut := w.run("config", "edit")
		if code != 0 || errOut != "" || out != "no change\n" || !w.h.Runner.Called(c.editor+" "+w.src) {
			t.Errorf("%v: exit %d %q %q, calls %q", c.vars, code, out, errOut, w.h.Runner.Calls())
		}
	}
}

func (w *world) editsTo(contents ...string) {
	w.reset(map[string]string{"EDITOR": "ed-stub"})
	w.h.Runner.On("ed-stub").Responds(func(c sys.Cmd) sys.Result {
		if len(contents) > 0 {
			_ = os.WriteFile(c.Args[len(c.Args)-1], []byte(contents[0]), 0o600)
			contents = contents[1:]
		}
		return sys.Result{}
	})
}

func TestEditChecksThenApplies(t *testing.T) {
	w := newWorld(t)
	before, _ := os.ReadFile(w.src)
	edited := strings.Replace(string(before), `"prefix": "/abox"`, `"prefix": "/box"`, 1)
	if edited == string(before) {
		t.Fatal("the fixture has no /abox prefix")
	}
	w.editsTo(edited)
	w.h.Runner.On("sudo")
	code, _, errOut := w.run("config", "edit")
	if code != 0 || errOut != "" || !w.h.Runner.Called("sudo abox config sync") {
		t.Errorf("valid: exit %d %q, calls %q", code, errOut, w.h.Runner.Calls())
	}
	if !w.h.Runner.Called("export smoke") {
		t.Errorf("no render check: %q", w.h.Runner.Calls())
	}

	w = newWorld(t)
	before, _ = os.ReadFile(w.src)
	w.editsTo("{ not json\n")
	w.h.Prompt.Answers = []string{"d"}
	code, out, errOut := w.run("config", "edit")
	after, _ := os.ReadFile(w.src)
	if code != 0 || errOut == "" || !strings.Contains(out, "discarded: <ROOT>/home/tester/.abox/config.json is as it was") ||
		string(after) != string(before) || w.h.Runner.Called("sudo") {
		t.Errorf("invalid: exit %d %q %q, file changed %v", code, out, errOut, string(after) != string(before))
	}
	want := clitest.LoadBoxCase(t, "config/validate-broken")
	if _, words, _ := strings.Cut(strings.TrimSpace(want.Stderr), ": "); errOut != "<ROOT>/home/tester/.abox/config.json: "+words+"\n" {
		t.Errorf("not config validate's words: %q, want %q", errOut, want.Stderr)
	}
}

// As root for a non-root admin the editor runs as the admin (runuser, their HOME and USER); the apply runs in process.
func TestEditAsRootRunsTheEditorAsTheAdmin(t *testing.T) {
	w := newWorld(t)
	w.ownIDs = true
	w.reset(map[string]string{"ABOX_TEST": "", "EDITOR": "nano"})
	w.h.Env.IsRoot = func() bool { return true }
	w.h.Runner.On("runuser")
	if code, _, errOut := w.run("config", "edit"); code != 0 {
		t.Fatalf("exit %d %s", code, errOut)
	}
	want := "runuser -u tester -- env HOME=" + w.home + " USER=tester nano " + w.src
	if !w.h.Runner.Called(want) {
		t.Errorf("calls %q, want %q", w.h.Runner.Calls(), want)
	}

	w = newWorld(t)
	w.ownIDs = true
	before, _ := os.ReadFile(w.src)
	w.reset(map[string]string{"ABOX_TEST": "1", "EDITOR": "nano"})
	w.h.Env.IsRoot = func() bool { return true }
	w.h.Runner.On("nano").Responds(func(c sys.Cmd) sys.Result {
		_ = os.WriteFile(c.Args[len(c.Args)-1], []byte(strings.Replace(string(before), `"prefix": "/abox"`, `"prefix": "/box"`, 1)), 0o600)
		return sys.Result{}
	})
	w.h.Prompt.Answers = []string{"n"}
	code, out, errOut := w.run("config", "edit")
	if code != 0 || !strings.Contains(out, "differences to deploy:") || !strings.HasSuffix(out, "not applied. Run sudo abox config sync when you are ready\n") ||
		w.h.Runner.Called("sudo") {
		t.Errorf("in process: exit %d %q %q, calls %q", code, out, errOut, w.h.Runner.Calls())
	}
}

func TestEditRefusals(t *testing.T) {
	w := newWorld(t)
	_ = os.Remove(w.src)
	code, out, errOut := w.run("config", "edit")
	clitest.CheckBoxCase(t, "config/edit-missing", clitest.BoxCase{Exit: code, Stdout: out, Stderr: errOut})
	w = newWorld(t)
	w.reset(map[string]string{"EDITOR": "ed -w"})
	w.h.Runner.On("ed -w").Fails(sys.ErrNotFound)
	if code, _, errOut := w.run("config", "edit"); code != 1 || errOut != "abox: could not run the editor \"ed -w\" because it was not found. Set VISUAL or EDITOR to one program\n" {
		t.Errorf("words: exit %d %q", code, errOut)
	}
	w = newWorld(t)
	if code, _, _ := w.run("config", "edit", "extra"); code != 2 || len(w.h.Runner.Calls()) > 2 {
		t.Errorf("an argument: exit %d, calls %q", code, w.h.Runner.Calls())
	}
}

// From the client, config edit runs with sudo (the FIFO path, the remembered password), though the box does not demand
// root: as the admin, it opens the editor and runs sudo abox config sync itself.
func TestTheClientRunsConfigEditWithSudo(t *testing.T) {
	var c *cli.Command
	for _, k := range registry().All() {
		if strings.Join(k.Path, " ") == "config edit" {
			c = k
		}
	}
	if c == nil {
		t.Fatal("no config edit")
	}
	if !c.SudoOnBox || c.Needs&cli.NeedRoot != 0 || c.Remote != cli.RemoteInteractive {
		t.Errorf("config edit: %+v", c.Spec)
	}
}

func TestConfigVerbsRunOnABox(t *testing.T) {
	h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
	if code := h.Run(registry(), "config", "show"); code != 1 || !strings.Contains(h.Err.String(), `"config show" runs on a box`) {
		t.Errorf("exit %d %q", code, h.Err.String())
	}
}

// A refusal before the checks (another apply lock holder) changes nothing; the verb puts its edit back.
func TestAnApplyEditRefusedBeforeItBeganIsNotStarted(t *testing.T) {
	w := newWorld(t)
	held, err := sys.AcquireApplyLock(context.Background(), filepath.Join(w.root, "etc", "abox"), func(string) string { return "" }, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	old := engine.ApplyLockWait
	engine.ApplyLockWait = 300 * time.Millisecond
	defer func() { engine.ApplyLockWait = old }()
	started, err := adminfiles.ApplyEdit(context.Background(), &w.h.Env.Env, false, "not applied")
	if started || err == nil || !strings.Contains(err.Error(), "is changing this box") {
		t.Fatalf("started %v, err %v", started, err)
	}
}
