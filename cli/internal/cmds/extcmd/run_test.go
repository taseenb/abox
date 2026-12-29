package extcmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

const runExtension = `{"format": 1, "id": "hi", "version": "1.0.0", "name": "Hi", "description": "An entry.", "icon": "icon.png",
  "options": {"greeting": {"type": "string", "default": "hello", "description": "The greeting."},
    "times": {"type": "number", "default": 1, "description": "How often."}},
  "ops": {"hello": {"summary": "Say hello", "args": {"name": {"type": "string", "description": "Who."},
      "count": {"type": "number", "description": "How many."}, "key": {"type": "secret", "description": "A key."},
      "mode": {"type": "string", "enum": ["fast", "safe"], "description": "How."}}},
    "status": {"summary": "The status", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts"]}},
  "services": {"beat": {}},
  "checks": [{"name": "ready"}, {"name": "outside"}]}`

const runMain = `import { writeFileSync } from "node:fs";
export const ops = {
  hello({ args, options }, ctx) {
    ctx.log("greeting " + args.name);
    return { greeting: options.greeting + ", " + args.name + "!", times: options.times };
  },
};
export const services = { async beat(ctx) {} };
export const checks = {
  ready(ctx) {
    writeFileSync(ctx.env.TMPDIR + "/beat", "1");
    return ctx.options.greeting === "hey" ? true : "the greeting is " + ctx.options.greeting;
  },
  outside(ctx) {
    writeFileSync(ctx.env.ABOX_EXT_DIR + "/beat", "1");
    return true;
  },
};
`

func runFolder(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "hi")
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"extension.json": runExtension, "main.ts": runMain, "bin/op.ts": "console.log('{}');\n",
		"icon.png": string(ext.PlaceholderIcon())} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// isLocalRun: c runs the runner from a scratch folder it may write.
func isLocalRun(c sys.Cmd) bool {
	i := slices.IndexFunc(c.Args, func(a string) bool { return strings.HasSuffix(a, "/"+ext.LocalRunnerFile) })
	return i > 0 && slices.Contains(c.Args[:i], "--allow-fs-write="+filepath.Dir(c.Args[i]))
}

// fakeNode answers the version, the exports check (an old Node: the box checks) and the local run.
func fakeNode(h *clitest.Harness, version string, run func(sys.Cmd) sys.Result) {
	h.Runner.On("node", "-p", "process.versions.node").Prints(version + "\n")
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "node" && slices.Contains(c.Args, "-e") }).Responds(marked(`{"node": "24.16.0"}`))
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "node" && len(c.Args) > 5 && isLocalRun(c) }).Responds(run)
}

func runIt(h *clitest.Harness, args ...string) (int, string) {
	reg := cli.NewRegistry()
	Register(reg, nil)
	code := h.Run(reg, append([]string{"ext", "run"}, args...)...)
	return code, h.Out.String() + h.Err.String()
}

func localRunCall(t *testing.T, h *clitest.Harness) systest.FakeCall {
	t.Helper()
	for _, c := range h.Runner.Recorded() {
		if len(c.Cmd.Args) > 5 && isLocalRun(c.Cmd) {
			return c
		}
	}
	t.Fatalf("no local run among %q", h.Runner.Calls())
	return systest.FakeCall{}
}

// An op runs under the permission model with a clean environment; its request carries the typed args, the options
// (defaults and --set) and the secret, which is in no word, no environment and no output; seal and set print names.
func TestExtRunRunsAnOpUnderThePermissionModel(t *testing.T) {
	t.Parallel()
	dir := runFolder(t)
	secretFile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(secretFile, []byte("SEKRIT-42\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
	fakeNode(h, "26.15.1", func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte(`{"result": {"greeting": "hey, you!"}, "seal": {"token": "SEALED-VALUE"}, "set": {"mode": "fast"}}` + "\n")}
	})
	code, out := runIt(h, dir, "op", "hello", "name=you", "count=2", "--set", "greeting=hey", "--secret", "key="+secretFile)
	if code != 0 || !strings.Contains(out, `"greeting": "hey, you!"`) || !strings.Contains(out, "would seal token\nwould set mode\n") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	call := localRunCall(t, h)
	words := strings.Join(call.Cmd.Args, " ")
	real, _ := filepath.EvalSymlinks(dir)
	for _, want := range []string{"--permission", "--allow-fs-read=" + real, "op hello " + real + "/main.ts"} {
		if !strings.Contains(words, want) {
			t.Errorf("the run's words lack %q: %s", want, words)
		}
	}
	for _, not := range []string{"--allow-child-process", "--allow-worker", "--allow-addons", "--allow-fs-write=" + real} {
		if strings.Contains(words, not) {
			t.Errorf("the run's words allow %q: %s", not, words)
		}
	}
	if !call.Cmd.CleanEnv {
		t.Error("the run inherits this shell's environment")
	}
	var request struct {
		Op      string         `json:"op"`
		Args    map[string]any `json:"args"`
		Options map[string]any `json:"options"`
	}
	if err := json.Unmarshal([]byte(call.Stdin.Text()), &request); err != nil {
		t.Fatal(err)
	}
	if request.Op != "hello" || request.Args["name"] != "you" || request.Args["count"] != 2.0 || request.Args["key"] != "SEKRIT-42" ||
		request.Options["greeting"] != "hey" || request.Options["times"] != 1.0 {
		t.Errorf("request %+v", request)
	}
	for _, where := range []string{words, strings.Join(call.Cmd.Env, " "), out} {
		if strings.Contains(where, "SEKRIT-42") || strings.Contains(where, "SEALED-VALUE") {
			t.Errorf("a secret leaks into %q", where)
		}
	}
	if !slices.Contains(call.Cmd.Env, `ABOX_EXT_OPTIONS={"greeting":"hey","times":1}`) {
		t.Errorf("env %q", call.Cmd.Env)
	}
}

// A refusal answer exits 1; an {error} answer says the op failed.
func TestExtRunSaysAnOpsFailure(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ answer, want string }{
		{`{"result": {"error": "no such user"}}`, "no such user"},
		{`{"error": "boom"}`, "hi.hello fails: boom"},
	} {
		h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
		fakeNode(h, "26.15.1", func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(c.answer + "\n"), ExitCode: 0} })
		if code, out := runIt(h, runFolder(t), "op", "hello"); code != 1 || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d:\n%s", c.answer, code, out)
		}
	}
}

// A check's verdict is the runner's exit: 0 ok, 3 a warning, else the failure; a check gets ABOX_HOOK=check.
func TestExtRunSaysACheckVerdict(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		exit       int
		stderr     string
		code       int
		want, json string
	}{
		{0, "", 0, "ok\n", `"verdict":"ok"`},
		{3, "a log line\nslow disk\n", 0, "warning: slow disk", `"text":"slow disk"`},
		{1, "not ready\n", 1, "not ready", `"verdict":"failed"`},
	} {
		for _, asJSON := range []bool{false, true} {
			h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
			fakeNode(h, "26.15.1", func(sys.Cmd) sys.Result { return sys.Result{ExitCode: c.exit, Stderr: []byte(c.stderr)} })
			args := []string{runFolder(t), "check", "ready"}
			want := c.want
			if asJSON {
				args, want = append(args, "--json"), c.json
			}
			code, out := runIt(h, args...)
			if code != c.code || !strings.Contains(out, want) {
				t.Errorf("exit %d (json %v): exit %d, want %d and %q:\n%s", c.exit, asJSON, code, c.code, want, out)
			}
			if !slices.Contains(localRunCall(t, h).Cmd.Env, "ABOX_HOOK=check") {
				t.Errorf("a check's env lacks ABOX_HOOK=check")
			}
		}
	}
}

// A service streams its output in its own process group (Ctrl-C reaches abox, which stops it with SIGTERM).
func TestExtRunRunsAServiceUntilItStops(t *testing.T) {
	t.Parallel()
	h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
	fakeNode(h, "26.15.1", func(sys.Cmd) sys.Result { return sys.Result{Stderr: []byte("beating\n")} })
	code, out := runIt(h, runFolder(t), "service", "beat")
	call := localRunCall(t, h)
	if code != 0 || !strings.Contains(out, "beating\n") || !strings.Contains(out, "beat stopped") || !call.Cmd.NewProcessGroup || call.Cmd.Stderr == nil {
		t.Fatalf("exit %d, group %v:\n%s", code, call.Cmd.NewProcessGroup, out)
	}
}

// A declared command runs on a box; an unknown name, a bad KEY=VALUE, a secret as a word, an unreadable secret and a
// bad --set are usage errors; none runs the entry.
func TestExtRunRefusesWhatItCannotRun(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"op", "status"}, 1, "status runs a command, which runs on a box. Try it there with abox -b BOX ext dev"},
		{[]string{"op", "bye"}, 2, "extension hi declares no op bye. Its ops that run here: hello"},
		{[]string{"check", "gone"}, 2, "declares no check gone"},
		{[]string{"op", "hello", "count=many"}, 2, "count is a number"},
		{[]string{"op", "hello", "name"}, 2, `"name" is not KEY=VALUE`},
		// checked as the box checks them (ext.DecodeOpArgs), not by type only
		{[]string{"op", "hello", "mode=slow"}, 2, "hi.hello's arguments do not fit: mode is not one of fast, safe"},
		{[]string{"op", "hello", "name=a\tb"}, 2, "hi.hello's arguments do not fit: name holds a control character"},
		{[]string{"op", "hello", "key=SEKRIT"}, 2, "key is a secret, so it never goes on the command line"},
		{[]string{"op", "hello", "--secret", "key=/no/such/file"}, 2, "--secret key: /no/such/file cannot be read"},
		{[]string{"op", "hello", "--secret", "name=-"}, 2, "name is not one of hi.hello's secret arguments"},
		{[]string{"op", "hello", "--set", "times=lots"}, 2, "--set times"},
		{[]string{"op", "hello", "--set", "colour=red"}, 2, "hi has no option colour"},
		{[]string{"check", "ready", "x=1"}, 2, "only an op takes KEY=VALUE arguments"},
		{[]string{"hook", "ready"}, 2, "ext run takes an extension's folder"},
		{[]string{"service", "beat", "--secret", "key=-"}, 2, "only an op takes KEY=VALUE arguments and --secret"},
	} {
		h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
		fakeNode(h, "26.15.1", func(sys.Cmd) sys.Result { t.Errorf("%q ran the entry", c.args); return sys.Result{} })
		code, out := runIt(h, append([]string{runFolder(t)}, c.args...)...)
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%q: exit %d, want %d and %q:\n%s", c.args, code, c.code, c.want, out)
		}
	}
}

// Below 22.18, or a 23 below 23.6, Node strips no types: refused before anything runs; 23.6 and 24 warn once; 26 says
// nothing.
func TestExtRunJudgesTheLocalNode(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		version string
		code    int
		want    string
		warns   int
	}{
		{"22.12.0", 1, "this Node is 22.12.0, and ext run needs a Node that strips types (22.18 or newer)", 0},
		{"23.5.0", 1, "this Node is 23.5.0, and ext run needs a Node that strips types (23.6 or newer). Install a newer Node", 0},
		{"23.6.0", 0, "Hello", 1},
		{"24.16.0", 0, "Hello", 1},
		{"26.15.1", 0, "Hello", 0},
	} {
		h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
		fakeNode(h, c.version, func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(`{"result": "Hello"}` + "\n")} })
		code, out := runIt(h, runFolder(t), "op", "hello")
		if code != c.code || !strings.Contains(out, c.want) || strings.Count(out, "the box runs 26") != c.warns {
			t.Errorf("%s: exit %d, want %d, %q and %d warnings:\n%s", c.version, code, c.code, c.want, c.warns, out)
		}
	}
}

// From Node 25 a local run gets the network only when its op declares it, as the box's sandbox gives it; an older
// Node's permission model does not cover the network (it refuses --allow-net), so it never gets the flag.
func TestExtRunGivesTheNetworkOnlyWhenDeclared(t *testing.T) {
	t.Parallel()
	networked := strings.Replace(runExtension, `"summary": "Say hello",`, `"summary": "Say hello", "network": true,`, 1)
	for _, c := range []struct {
		version  string
		manifest string
		net      bool
	}{
		{"26.15.1", networked, true},
		{"25.8.2", networked, true},
		{"26.15.1", runExtension, false},
		{"24.16.0", networked, false},
	} {
		dir := runFolder(t)
		if err := os.WriteFile(filepath.Join(dir, "extension.json"), []byte(c.manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
		fakeNode(h, c.version, func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(`{"result": "Hello"}` + "\n")} })
		if code, out := runIt(h, dir, "op", "hello"); code != 0 {
			t.Fatalf("%s: exit %d:\n%s", c.version, code, out)
		}
		if args := localRunCall(t, h).Cmd.Args; slices.Contains(args, "--allow-net") != c.net {
			t.Errorf("%s, network %v: the run's words %q", c.version, c.manifest == networked, args)
		}
	}
}

// stripsTypes: the node on PATH if it strips types by default (22.18 or newer), else a skip.
func stripsTypes(t *testing.T) {
	t.Helper()
	out, err := exec.Command("node", "-p", "process.versions.node").Output()
	var major, minor int
	if _, serr := fmt.Sscanf(string(out), "%d.%d", &major, &minor); err != nil || serr != nil || major < 22 || major == 22 && minor < 18 {
		t.Skipf("no node on PATH that strips types (%q)", out)
	}
}

// For real, with the local Node: the op answers its greeting with --set's option, and the check reads it too; the
// scratch folder (TMPDIR) is written, the extension's folder is not.
func TestExtRunRunsTheEntryForReal(t *testing.T) {
	t.Parallel()
	stripsTypes(t)
	dir := runFolder(t)
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"op", "hello", "name=you", "--set", "greeting=hey"}, 0, `"greeting": "hey, you!"`},
		{[]string{"check", "ready", "--set", "greeting=hey"}, 0, "ok\n"},
		{[]string{"check", "ready"}, 1, "the greeting is hello"},
		{[]string{"check", "outside"}, 1, "A local run reads only the extension's folder and writes only its scratch folder"},
	} {
		h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
		h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "node" }).Responds(func(c sys.Cmd) sys.Result {
			res, err := sys.OSRunner{}.Run(context.Background(), c)
			if err != nil {
				t.Errorf("%q: %v", c.Args, err)
			}
			return res
		})
		code, out := runIt(h, append([]string{dir}, c.args...)...)
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%q: exit %d, want %d and %q:\n%s", c.args, code, c.code, c.want, out)
		}
	}
}

// A local run refuses a link that leaves the folder, also one the tree builder skips (a dot path), and keeps one that
// stays inside (node_modules' .bin); it never gets the desktop session's bus or runtime folder.
func TestExtRunRefusesALinkOutOfTheFolder(t *testing.T) {
	t.Parallel()
	dir := runFolder(t)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("not the extension's"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "node_modules", ".bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../main.ts", filepath.Join(dir, "node_modules", ".bin", "main")); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
	fakeNode(h, "26.15.1", func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(`{"result": {}}` + "\n")} })
	if code, out := runIt(h, dir, "op", "hello", "name=you"); code != 0 {
		t.Fatalf("a link inside the folder: exit %d:\n%s", code, out)
	}
	if call := localRunCall(t, h); !slices.Contains(call.Cmd.Unset, "XDG_RUNTIME_DIR") || !slices.Contains(call.Cmd.Unset, "DBUS_SESSION_BUS_ADDRESS") {
		t.Errorf("the run keeps the session's bus: unset %q", call.Cmd.Unset)
	}
	if err := os.Symlink(outside, filepath.Join(dir, ".cache")); err != nil {
		t.Fatal(err)
	}
	h = clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
	fakeNode(h, "26.15.1", func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(`{"result": {}}` + "\n")} })
	code, out := runIt(h, dir, "op", "hello", "name=you")
	if code == 0 || !strings.Contains(out, ".cache in the folder is a link that leaves it") {
		t.Errorf("a dot link out of the folder: exit %d:\n%s", code, out)
	}
	for _, c := range h.Runner.Recorded() {
		if isLocalRun(c.Cmd) && len(c.Cmd.Args) > 5 {
			t.Errorf("the run started: %s", c.Cmd.Describe())
		}
	}
}
