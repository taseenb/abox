package project_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/project"
	"github.com/taseenb/abox/cli/internal/cmds/repos"
	"github.com/taseenb/abox/cli/internal/render"
)

func registry() *cli.Registry {
	reg := cli.NewRegistry()
	repos.Register(reg, nil)
	project.Register(reg)
	return reg
}

type world struct {
	t          *testing.T
	root, home string
	src        string
	applies    int
}

// newWorld: a box whose admin's file configures o/Site (timeout_min 90), a/b and c/d.
func newWorld(t *testing.T) *world {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	w := &world{t: t, root: root, home: filepath.Join(root, "home", "tester")}
	w.src = filepath.Join(w.home, ".abox", "config.json")
	data, err := clitest.ReadGolden(t, filepath.Join(clitest.BoxGoldenDir(t), "fixtures", "config", "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "<ROOT>", root)
	text = strings.Replace(text, `"repos": []`, `"repos": [{"slug": "o/Site", "base": "main", "timeout_min": 90}, `+
		`{"slug": "a/b", "base": "main"}, {"slug": "c/d", "base": "main"}]`, 1)
	w.write(w.src, text)
	w.write(w.deployed(), text)
	// the box's tree holds the shipped catalog: the plans read it there
	shipped, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "extensions"))
	if err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(root, "opt", "abox", "extensions")
	if err := os.RemoveAll(tree); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(tree, os.DirFS(shipped)); err != nil {
		t.Fatal(err)
	}
	fakeApply(t, func(context.Context, *apply.Box, string) error {
		w.applies++
		w.write(w.deployed(), w.read()) // the admin's file deployed, as config sync does
		return nil
	})
	return w
}

func (w *world) write(path, text string) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) deployed() string { return filepath.Join(w.root, "etc", "abox", "config.json") }

func (w *world) read() string {
	w.t.Helper()
	data, err := os.ReadFile(w.src)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(data)
}

func (w *world) run(args ...string) (int, string, string) {
	w.t.Helper()
	code, out, errOut, _ := w.runOn(nil, args...)
	return code, out, errOut
}

// runOn runs args on a terminal whose answers are given (none: no terminal); the questions asked come back.
func (w *world) runOn(answers []string, args ...string) (int, string, string, []string) {
	w.t.Helper()
	h := clitest.New(map[string]string{"ABOX_ROOT": w.root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester"})
	if answers != nil {
		h.Env.InTTY, h.Env.ErrTTY, h.Env.In, h.Env.TermErr = true, true, strings.NewReader(""), h.Env.Err
		h.Prompt.Answers = answers
	}
	h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + w.home + ":/bin/bash\n")
	h.Runner.On("getent", "group", "1000").Prints("tester:x:1000:\n")
	code := h.Run(registry(), args...)
	return code, strings.ReplaceAll(h.Out.String(), w.root, "<ROOT>"), strings.ReplaceAll(h.Err.String(), w.root, "<ROOT>"),
		h.Prompt.Questions
}

func (w *world) want(args []string, code int, out string) {
	w.t.Helper()
	got, stdout, stderr := w.run(args...)
	if got != code || stdout != out {
		w.t.Errorf("%v: exit %d\n%s\nwant exit %d\n%s\nstderr %s", args, got, stdout, code, out, stderr)
	}
}

// applied: the apply's step line before a change's summary
const applied = "✓ Applied · nothing to restart\n"

func TestEachVerbAndItsJSON(t *testing.T) {
	w := newWorld(t)
	w.want([]string{"project", "list"}, 0, "no projects. Run abox project add NAME OWNER/REPO... to add one\n")
	w.want([]string{"project", "list", "--json"}, 0, `{"projects":[]}`+"\n")
	w.want([]string{"project", "add", "shop", "O/site", "a/b", "--max-parallel-runs", "2", "--yes"}, 0,
		applied+"added project shop (o/Site, a/b)\n")
	w.want([]string{"project", "add", "blog", "c/d", "--timeout-min", "30", "--json", "--yes"}, 0,
		`{"name":"blog","repos":["c/d"]}`+"\n")
	w.want([]string{"project", "list"}, 0, "shop: o/Site, a/b\nblog: c/d\n")
	w.want([]string{"project", "list", "--json"}, 0, `{"projects":[{"name":"shop","repos":["o/Site","a/b"],`+
		`"max_parallel_runs":2,"effective_timeout_min":90},{"name":"blog","repos":["c/d"],"timeout_min":30,`+
		`"effective_timeout_min":30}]}`+"\n")
	w.want([]string{"project", "show", "shop"}, 0, "shop: o/Site, a/b\n  max_parallel_runs: 2\n  timeout_min: 90 (its members')\n")
	w.want([]string{"project", "show", "blog"}, 0, "blog: c/d\n  timeout_min: 30\n")
	w.want([]string{"project", "show", "blog", "--json"}, 0,
		`{"name":"blog","repos":["c/d"],"timeout_min":30,"effective_timeout_min":30,"deployed":true}`+"\n")
	w.want([]string{"project", "remove", "blog", "--json", "--yes"}, 0, `{"name":"blog"}`+"\n")
	w.want([]string{"project", "remove", "shop", "--yes"}, 0, applied+"removed project shop\n")
	if strings.Contains(w.read(), `"projects"`) {
		t.Errorf("the last project gone, the key stays:\n%s", w.read())
	}
}

func TestSetAddsRemovesAndClears(t *testing.T) {
	w := newWorld(t)
	w.want([]string{"project", "add", "shop", "o/Site", "a/b", "--max-parallel-runs", "2", "--timeout-min", "40", "--yes"}, 0,
		applied+"added project shop (o/Site, a/b)\n")
	w.want([]string{"project", "set", "shop", "--add", "C/D", "--remove", "a/b", "--yes"}, 0,
		applied+"updated project shop (added c/d; removed a/b)\n")
	w.want([]string{"project", "show", "shop", "--json"}, 0, `{"name":"shop","repos":["o/Site","c/d"],`+
		`"max_parallel_runs":2,"timeout_min":40,"effective_timeout_min":40,"deployed":true}`+"\n")
	code, out, errOut := w.run("project", "set", "shop", "--max-parallel-runs", "0", "--timeout-min", "0", "--json", "--yes")
	if code != 0 || !strings.HasPrefix(out, `{"name":"shop","fields":[`) {
		t.Errorf("0 removes: exit %d %q %q", code, out, errOut)
	}
	w.want([]string{"project", "show", "shop"}, 0, "shop: o/Site, c/d\n  timeout_min: 90 (its members')\n")
}

// --harness names the harness a project's runs start on, shown by show; ” takes it away.
func TestSetHarness(t *testing.T) {
	w := newWorld(t)
	w.want([]string{"project", "add", "shop", "o/site", "--yes"}, 0, applied+"added project shop (o/Site)\n")
	if code, _, errOut := w.run("project", "set", "shop", "--harness", "claude-code", "--yes"); code != 1 ||
		!strings.Contains(errOut, "claude-code is not installed. Run sudo abox ext add claude-code first.") {
		t.Errorf("not installed: exit %d %q", code, errOut)
	}
	if code, _, errOut := w.run("project", "set", "shop", "--harness", "nope", "--yes"); code != 2 ||
		!strings.Contains(errOut, "--harness takes a harness's id or alias") {
		t.Errorf("no harness: exit %d %q", code, errOut)
	}
	both := strings.Replace(w.read(), `"extensions": {`, `"extensions": {"claude-code": {"models": {"default": "deepseek/deepseek-flash"}}, `, 1)
	w.write(w.src, both)
	w.write(w.deployed(), both)
	w.want([]string{"project", "set", "shop", "--harness", "claude", "--yes"}, 0, applied+"updated project shop (harness)\n")
	w.want([]string{"project", "show", "shop"}, 0, "shop: o/Site\n  timeout_min: 90 (its members')\n  harness: claude-code\n")
	w.want([]string{"project", "set", "shop", "--harness", "", "--yes"}, 0, applied+"updated project shop (harness)\n")
	if strings.Contains(w.read(), `"harness"`) {
		t.Errorf("'' leaves it:\n%s", w.read())
	}
}

func TestTheRefusals(t *testing.T) {
	w := newWorld(t)
	w.want([]string{"project", "add", "shop", "o/site", "--yes"}, 0, applied+"added project shop (o/Site)\n")
	before := w.read()
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"project", "show", "nope"}, 1, "no project named nope. Run abox project list to see them"},
		{[]string{"project", "set", "nope", "--add", "a/b", "--yes"}, 1, "no project named nope"},
		{[]string{"project", "remove", "nope", "--yes"}, 1, "no project named nope"},
		{[]string{"project", "add", "shop", "a/b", "--yes"}, 1, "A project named shop already exists. Run abox project set shop to change it."},
		{[]string{"project", "add", "Demo", "a/b", "--yes"}, 1,
			"Demo is not a valid project name. Use 2 to 32 lowercase letters, digits and hyphens, starting with a letter."},
		{[]string{"project", "add", "status", "a/b", "--yes"}, 1, "status is an abox command, so it cannot name a project. Choose another name."},
		{[]string{"project", "add", "login", "a/b", "--yes"}, 1, "login is an abox command, so it cannot name a project. Choose another name."},
		{[]string{"project", "add", "web2", "x/y", "--yes"}, 1, "x/y is not a configured repository. Run abox repos add x/y first."},
		{[]string{"project", "add", "web2", "o/site", "--yes"}, 1, "o/Site is in the project shop. Run abox project set shop --remove o/Site first."},
		{[]string{"project", "set", "shop", "--add", "x/y", "--yes"}, 1, "x/y is not a configured repository. Run abox repos add x/y first."},
		{[]string{"project", "set", "shop", "--remove", "o/site", "--yes"}, 1,
			"o/Site is the only repository of shop. Run abox project remove shop to remove the project."},
		{[]string{"project", "add", "web2", "--yes"}, 2, "project add needs a name and its repositories"},
		{[]string{"project", "add", "web2", "a/b", "--max-parallel-runs", "x", "--yes"}, 2, "--max-parallel-runs takes a whole number"},
		{[]string{"project", "add", "web2", "a/b", "--max-parallel-runs", "5", "--yes"}, 1, "projects[1].max_parallel_runs"},
		{[]string{"project", "set", "shop", "--timeout-min", "-1", "--yes"}, 2, "--timeout-min takes a whole number of minutes"},
		{[]string{"project", "show"}, 2, "project show needs one project, NAME"},
		{[]string{"project", "remove", "--yes"}, 2, "project remove needs one project, NAME"},
		{[]string{"repos", "remove", "o/site", "--yes"}, 1, "o/site is the only member of the project shop. Run abox project remove shop first"},
	} {
		code, _, errOut := w.run(c.args...)
		if code != c.code || !strings.Contains(errOut, c.err) {
			t.Errorf("%v: exit %d %q (want %d %q)", c.args, code, errOut, c.code, c.err)
		}
	}
	if w.read() != before {
		t.Error("a refusal changed the file")
	}
	// a project may be named like a repository's short name (o/site)
	w.want([]string{"project", "add", "site", "a/b", "--yes"}, 0, applied+"added project site (a/b)\n")
}

// On a terminal the plan is shown and Apply the plan? asked: a no changes nothing, a yes applies. With no terminal and
// no --yes nothing changes, and the command with --yes is named; --json needs --yes.
func TestTheVerbsPlanAskAndApply(t *testing.T) {
	w := newWorld(t)
	w.want([]string{"project", "add", "tools", "a/b", "c/d", "--yes"}, 0, applied+"added project tools (a/b, c/d)\n")
	before, applies := w.read(), w.applies
	code, out, errOut := w.run("project", "add", "shop", "o/site", "--timeout-min", "30")
	if code != 1 || out != "" || !strings.Contains(errOut, "abox: Not applied, because there is no terminal to ask. Run sudo abox "+
		"project add shop o/site --timeout-min 30 --yes to apply it.\n") {
		t.Errorf("no terminal: exit %d %q %q", code, out, errOut)
	}
	if code, _, errOut := w.run("project", "remove", "tools", "--json"); code != 2 ||
		!strings.Contains(errOut, "project remove --json needs --yes, because --json asks no questions") {
		t.Errorf("--json: exit %d %q", code, errOut)
	}
	code, out, _, asked := w.runOn([]string{"n"}, "project", "add", "shop", "o/site")
	if code != 0 || !strings.Contains(out, "differences to deploy") || !strings.HasSuffix(out, "nothing was changed\n") ||
		len(asked) != 1 || asked[0] != "Apply the plan? [Y/n] " {
		t.Errorf("no: exit %d %q %q", code, out, asked)
	}
	if w.read() != before || w.applies != applies {
		t.Error("a no or no terminal changed the file or applied")
	}
	code, out, _, _ = w.runOn([]string{"y"}, "project", "add", "shop", "o/site")
	if code != 0 || !strings.HasSuffix(out, "added project shop (o/Site)\n") || w.applies != applies+1 {
		t.Errorf("yes: exit %d %q", code, out)
	}
	w.want([]string{"project", "show", "shop"}, 0, "shop: o/Site\n  timeout_min: 90 (its members')\n")
}

// A repository of another project is a move: asked first (a no changes nothing), sent with the move flag on a yes or
// --yes; one edit takes it from the other project.
func TestAMoveIsAsked(t *testing.T) {
	w := newWorld(t)
	w.want([]string{"project", "add", "tools", "a/b", "c/d", "--yes"}, 0, applied+"added project tools (a/b, c/d)\n")
	w.want([]string{"project", "add", "shop", "o/site", "--yes"}, 0, applied+"added project shop (o/Site)\n")
	before := w.read()
	code, out, _, asked := w.runOn([]string{"n"}, "project", "set", "shop", "--add", "a/b")
	if code != 0 || out != "nothing was changed\n" || len(asked) != 1 || asked[0] != "a/b is in the project tools. Move it to shop? [y/N] " ||
		w.read() != before {
		t.Errorf("no: exit %d %q %q", code, out, asked)
	}
	code, out, _, asked = w.runOn([]string{"y", "y"}, "project", "set", "shop", "--add", "a/b")
	if code != 0 || !strings.Contains(out, "updated project shop (") || !strings.Contains(out, "moved a/b from tools") || len(asked) != 2 ||
		asked[1] != "Apply the plan? [Y/n] " {
		t.Errorf("yes: exit %d %q %q", code, out, asked)
	}
	w.want([]string{"project", "list"}, 0, "tools: c/d\nshop: o/Site, a/b\n")
	w.want([]string{"project", "set", "tools", "--add", "a/b", "--yes"}, 0, applied+"updated project tools (moved a/b from shop)\n")
	w.want([]string{"project", "list"}, 0, "tools: c/d, a/b\nshop: o/Site\n")
}

// A rename plans and applies as the other verbs do; the new name passes a new project's checks; the renames file
// tells agentd's thread records the project's new name.
func TestARenameIsCheckedPlannedAndApplied(t *testing.T) {
	w := newWorld(t)
	w.want([]string{"project", "add", "tools", "a/b", "--yes"}, 0, applied+"added project tools (a/b)\n")
	w.want([]string{"project", "add", "shop", "o/site", "--yes"}, 0, applied+"added project shop (o/Site)\n")
	before := w.read()
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"project", "rename", "shop"}, 2, "project rename needs a project and its new name, NAME NEW"},
		{[]string{"project", "rename", "shop", "tools", "--yes"}, 1, "A project named tools already exists. Run abox project set tools to change it."},
		{[]string{"project", "rename", "shop", "Store", "--yes"}, 1, "Store is not a valid project name."},
		{[]string{"project", "rename", "nope", "store", "--yes"}, 1, "no project named nope."},
		{[]string{"project", "rename", "shop", "store"}, 1, "abox: Not applied, because there is no terminal to ask. Run sudo abox project rename shop store --yes to apply it."},
	} {
		code, _, errOut := w.run(c.args...)
		if code != c.code || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: exit %d %q", c.args, code, errOut)
		}
	}
	if w.read() != before {
		t.Fatal("a refusal changed the file")
	}
	w.want([]string{"project", "rename", "shop", "store", "--yes"}, 0, applied+"renamed project shop to store\n")
	w.want([]string{"project", "list"}, 0, "tools: a/b\nstore: o/Site\n")
	data, err := os.ReadFile(filepath.Join(w.root, "etc", "abox", "project-renames.json"))
	if err != nil || !strings.Contains(string(data), `"from": "shop"`) {
		t.Errorf("the renames file: %s %v", data, err)
	}
}

// Show says "not applied yet" while the deployed configuration lacks the project as configured (the web's badge), and
// the project's limit when a member's own differs; project set NAME with no change applies it; repos set on a member's
// limits warns that the project's apply.
func TestShowSaysNotAppliedAndTheLimits(t *testing.T) {
	w := newWorld(t)
	w.want([]string{"repos", "set", "o/Site", "--max-parallel-runs", "4", "--yes"}, 0, applied+"updated o/Site (max_parallel_runs)\n")
	w.want([]string{"project", "add", "shop", "o/Site", "a/b", "--yes"}, 0, applied+"added project shop (o/Site, a/b)\n")
	limits := "shop: o/Site, a/b\n  timeout_min: 90 (its members')\n  shop runs one task at a time (o/Site ran up to 4).\n"
	w.want([]string{"project", "show", "shop"}, 0, limits)
	w.want([]string{"project", "show", "shop", "--json"}, 0, `{"name":"shop","repos":["o/Site","a/b"],"effective_timeout_min":90,`+
		`"deployed":true,"limits":"shop runs one task at a time (o/Site ran up to 4)."}`+"\n")
	// the deployed configuration as it was before the project
	before := strings.Replace(w.read(), `"projects"`, `"projects-gone"`, 1)
	w.write(w.deployed(), before)
	// the box's own form, which a client's relay rewrites: abox -b lab project set
	w.want([]string{"project", "show", "shop"}, 0, limits+"  not applied yet. Run sudo abox project set shop --yes to apply it.\n")
	if _, out, _ := w.run("project", "show", "shop"); !strings.Contains(relayed(out), "Run abox -b lab project set shop --yes") {
		t.Errorf("from a client: %q", relayed(out))
	}
	applies := w.applies
	w.want([]string{"project", "set", "shop", "--yes"}, 0, applied+"applied project shop as configured\n")
	if w.applies != applies+1 {
		t.Errorf("project set shop --yes applied %d times", w.applies-applies)
	}
	w.want([]string{"project", "show", "shop"}, 0, limits)
	w.want([]string{"project", "set", "shop", "--max-parallel-runs", "4", "--yes"}, 0, applied+"updated project shop (max_parallel_runs)\n")
	w.want([]string{"project", "show", "shop"}, 0, "shop: o/Site, a/b\n  max_parallel_runs: 4\n  timeout_min: 90 (its members')\n")
	w.want([]string{"project", "set", "shop", "--max-parallel-runs", "2", "--yes"}, 0, applied+"updated project shop (max_parallel_runs)\n")
	w.want([]string{"project", "show", "shop"}, 0, "shop: o/Site, a/b\n  max_parallel_runs: 2\n  timeout_min: 90 (its members')\n"+
		"  shop runs up to 2 tasks at a time (o/Site ran up to 4).\n")
	code, _, errOut := w.run("repos", "set", "o/site", "--max-parallel-runs", "3", "--yes")
	if want := "abox: warning: o/site is in the project shop, so its limits are the project's. " +
		"Run sudo abox project set shop --max-parallel-runs 3 to change them.\n"; code != 0 || !strings.Contains(errOut, want) ||
		!strings.Contains(relayed(errOut), "Run abox -b lab project set shop --max-parallel-runs 3") {
		t.Errorf("repos set on a member: exit %d %q", code, errOut)
	}
	if code, _, errOut := w.run("repos", "set", "c/d", "--max-parallel-runs", "3", "--yes"); code != 0 || strings.Contains(errOut, "is in the project") {
		t.Errorf("repos set on a lone repository: exit %d %q", code, errOut)
	}
}

// relayed: s as a client's relay shows it, for a box that is not its default (render.HintWriter).
func relayed(s string) string {
	var b strings.Builder
	h := render.NewHintWriter(&b, render.ClientHint("lab", false))
	_, _ = h.Write([]byte(s))
	_ = h.Close()
	return b.String()
}
