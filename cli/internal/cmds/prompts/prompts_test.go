package prompts_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/prompts"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/sys"
)

// world: a config-verbs box with the seven prompts, the admin tester, EDITOR=ed-stub, and a deploying apply.
type world struct {
	t      *testing.T
	root   string
	home   string
	src    string // ~tester/.abox/prompts
	dep    string // /etc/abox/prompts
	h      *clitest.Harness
	edits  []func(path string)
	editor []string // the files the editor opened
	runs   int      // the applies
	clock  time.Time
}

func repo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func newWorld(t *testing.T) *world {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	clitest.WithHarness(t, root, "opencode")
	home := filepath.Join(root, "home", "tester")
	w := &world{t: t, root: root, home: home, src: filepath.Join(home, ".abox", "prompts"),
		dep: filepath.Join(root, "etc", "abox", "prompts"), clock: clitest.Now}
	admin := fixture(t, "admin.json", root)
	w.write(filepath.Join(home, ".abox", "config.json"), admin, 0o600)
	w.write(filepath.Join(root, "etc", "abox", "config.json"), admin, 0o644)
	w.write(filepath.Join(root, "etc", "credstore.encrypted", "abox-provider-deepseek.cred"), "sealed", 0o600)
	for _, p := range box.Prompts {
		data, err := os.ReadFile(filepath.Join(repo(t), filepath.FromSlash(p.Default)))
		if err != nil {
			t.Fatal(err)
		}
		w.write(filepath.Join(root, "opt", "abox", filepath.FromSlash(p.Default)), string(data), 0o444)
	}
	w.h = clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester", "PATH": "/usr/bin:/bin",
		"EDITOR": "ed-stub", "USER": "tester", "SUDO_USER": "tester", "TMPDIR": t.TempDir()})
	w.h.Env.AuditWrite = ops.AuditWrite
	w.h.Env.Now = func() time.Time { return w.clock }
	w.h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + home + ":/bin/bash\n")
	w.h.Runner.On("getent", "group", "1000").Prints("tester:x:1000:\n")
	w.h.Runner.On("ed-stub").Responds(func(c sys.Cmd) sys.Result {
		path := c.Args[len(c.Args)-1]
		w.editor = append(w.editor, path)
		if len(w.edits) > 0 {
			edit := w.edits[0]
			w.edits = w.edits[1:]
			edit(path)
		}
		return sys.Result{}
	})
	t.Cleanup(prompts.SetApply(func(_ context.Context, b *apply.Box, source string) error {
		w.runs++
		if now := b.PlanFor(source); now.Digest != b.Expect {
			return apply.ErrStale
		}
		b.Started = true
		set, problems, _, err := apply.ReadPrompts(w.h.Env.FS, b.PromptsSource, nil)
		if err != nil || problems != nil {
			t.Fatalf("the apply read %v %q", err, problems)
		}
		return b.DeployPrompts(set)
	}))
	return w
}

func fixture(t *testing.T, name, root string) string {
	t.Helper()
	data, err := clitest.ReadGolden(t, filepath.Join(clitest.BoxGoldenDir(t), "fixtures", "config", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "<ROOT>", root)
}

func (w *world) write(path, content string, mode os.FileMode) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		w.t.Fatal(err)
	}
}

func read(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return "<missing>"
	}
	return string(data)
}

func (w *world) def(name string) string {
	w.t.Helper()
	p, _ := box.PromptByName(name)
	data, err := os.ReadFile(filepath.Join(w.root, "opt", "abox", filepath.FromSlash(p.Default)))
	if err != nil {
		w.t.Fatal(err)
	}
	if p.Kind == box.PromptAgent {
		_, body, _ := box.SplitFrontMatter(data)
		return string(body)
	}
	return string(data)
}

// mine writes the admin's override of name (and its base unless ""), also deployed when deployed.
func (w *world) mine(name, text, base string, deployed bool) {
	w.t.Helper()
	dirs := []string{w.src}
	if deployed {
		dirs = append(dirs, w.dep)
	}
	for _, dir := range dirs {
		w.write(filepath.Join(dir, filepath.FromSlash(name)+".md"), text, 0o600)
		if base != "" {
			w.write(filepath.Join(dir, "base", filepath.FromSlash(name)+".md"), base, 0o600)
		}
	}
}

func (w *world) run(args ...string) (int, string, string) {
	w.t.Helper()
	w.h.Out.Reset()
	w.h.Err.Reset()
	reg := cli.NewRegistry()
	prompts.Register(reg, nil)
	code := w.h.Run(reg, args...)
	norm := func(s string) string { return strings.ReplaceAll(s, w.root, "<ROOT>") }
	return code, norm(w.h.Out.String()), norm(w.h.Err.String())
}

func (w *world) trail() [][3]any {
	w.t.Helper()
	p, err := box.PathsFromEnv(w.h.Env.Getenv, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	var out [][3]any
	for _, l := range clitest.AuditLines(w.t, ops.AuditPath(p)) {
		if l.Via != ops.ViaCLI || l.Actor.User != "tester" {
			w.t.Errorf("line %+v: via or actor", l)
		}
		out = append(out, [3]any{l.Op, l.Outcome, l.Args})
	}
	return out
}

const build = "Build {{ISSUE_JSON}} on {{BRANCH}}.\n"

func TestList(t *testing.T) {
	w := newWorld(t)
	code, out, errOut := w.run("prompts", "list")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d %q", code, errOut)
	}
	clitest.Golden(t, "list-none.txt", out)

	w.mine("run/build", build, w.def("run/build"), true)
	w.mine("run/correct", "Correct {{ISSUE_JSON}}: {{FEEDBACK}}.\n", "an older default\n", true)
	w.mine("agent/reviewer", "Review it.\n", "", false)
	if code, out, errOut = w.run("prompts", "list"); code != 0 || errOut != "" {
		t.Fatalf("exit %d %q", code, errOut)
	}
	clitest.Golden(t, "list-yours.txt", out)

	if code, out, _ = w.run("prompts", "list", "--json"); code != 0 {
		t.Fatalf("json: exit %d", code)
	}
	var l adminfiles.ListPrompts
	if err := json.Unmarshal([]byte(out), &l); err != nil || len(l.Prompts) != 7 || l.Problems == nil || l.Warnings == nil {
		t.Fatalf("json %v: %+v", err, l)
	}
	states := map[string]string{}
	for _, p := range l.Prompts {
		states[p.Name] = p.State
		if want := p.Name != "agent/reviewer"; p.Applied != want {
			t.Errorf("%s applied %v", p.Name, p.Applied)
		}
	}
	if states["run/build"] != box.PromptStateYours || states["run/correct"] != box.PromptStateChanged ||
		states["agent/reviewer"] != box.PromptStateUnknown || states["run/triage"] != box.PromptStateDefault {
		t.Errorf("states %v", states)
	}

	w.mine("run/triage", "Triage {{TEST}}.\n", "", false)
	_, out, _ = w.run("prompts", "list")
	if !strings.Contains(out, "<ROOT>/home/tester/.abox/prompts has problems. sudo abox config sync refuses it until they are fixed:\n  ") ||
		!strings.Contains(out, "{{TEST}}") {
		t.Errorf("problems:\n%s", out)
	}
}

func TestShow(t *testing.T) {
	w := newWorld(t)
	if code, out, _ := w.run("prompts", "show", "run/build"); code != 0 || out != w.def("run/build") {
		t.Errorf("the default in force: exit %d %q", code, out)
	}
	if code, _, errOut := w.run("prompts", "show", "--base", "run/build"); code != 1 ||
		errOut != "abox: run/build is abox's default. You have no override in <ROOT>/home/tester/.abox/prompts\n" {
		t.Errorf("no override's base: exit %d %q", code, errOut)
	}
	w.mine("run/build", build, "an older default\n", true)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"run/build"}, build},
		{[]string{"--default", "run/build"}, w.def("run/build")},
		{[]string{"--base", "run/build"}, "an older default\n"},
		{[]string{"agent/lead"}, w.def("agent/lead")},
	} {
		if code, out, errOut := w.run(append([]string{"prompts", "show"}, c.args...)...); code != 0 || out != c.want || errOut != "" {
			t.Errorf("%v: exit %d %q %q", c.args, code, out, errOut)
		}
	}
	if code, out, _ := w.run("prompts", "show", "--json", "--base", "run/build"); code != 0 ||
		out != `{"name":"run/build","which":"base","text":"an older default\n"}`+"\n" {
		t.Errorf("json: exit %d %q", code, out)
	}
	w.mine("agent/reviewer", "Review it.\n", "", false)
	if code, _, errOut := w.run("prompts", "show", "--base", "agent/reviewer"); code != 1 ||
		errOut != "abox: agent/reviewer has no base. Run sudo abox prompts keep agent/reviewer to record abox's current default as its base\n" {
		t.Errorf("no base: exit %d %q", code, errOut)
	}
	if code, _, errOut := w.run("prompts", "show", "--default", "--base", "run/build"); code != 2 ||
		!strings.Contains(errOut, "prompts show takes --default or --base, not both") {
		t.Errorf("both: exit %d %q", code, errOut)
	}
}

func TestNames(t *testing.T) {
	w := newWorld(t)
	want := `abox: "build" is not a prompt. The prompts are run/triage, run/build, run/correct, agent/lead, agent/builder, agent/reviewer, agent/triage` + "\n"
	for _, verb := range []string{"show", "diff", "backups", "edit", "reset", "keep"} {
		if code, _, errOut := w.run("prompts", verb, "build"); code != 1 || errOut != want {
			t.Errorf("%s: exit %d %q", verb, code, errOut)
		}
		if code, _, errOut := w.run("prompts", verb); code != 2 || !strings.Contains(errOut, "prompts "+verb+" takes one prompt's name: run/triage, ") {
			t.Errorf("%s without a name: exit %d %q", verb, code, errOut)
		}
	}
	if code, _, errOut := w.run("prompts", "restore", "run/build"); code != 2 || !strings.Contains(errOut, "prompts restore takes a prompt's name and a backup's stamp") {
		t.Errorf("restore: exit %d %q", code, errOut)
	}
	if len(w.editor) != 0 || w.runs != 0 {
		t.Errorf("editor %q, applies %d", w.editor, w.runs)
	}
}

func TestDiff(t *testing.T) {
	w := newWorld(t)
	if code, out, _ := w.run("prompts", "diff", "run/build"); code != 0 ||
		out != "run/build is abox's default. You have no override in <ROOT>/home/tester/.abox/prompts\n" {
		t.Errorf("none: exit %d %q", code, out)
	}
	w.mine("run/build", w.def("run/build"), w.def("run/build"), true)
	if code, out, _ := w.run("prompts", "diff", "run/build"); code != 0 || out != "your run/build is abox's default, word for word\n" {
		t.Errorf("the same: exit %d %q", code, out)
	}
	if code, out, _ := w.run("prompts", "diff", "--change", "run/build"); code != 0 ||
		out != "abox's default of run/build is the one you wrote yours against: nothing changed\n" {
		t.Errorf("no change: exit %d %q", code, out)
	}
	w.mine("run/build", build, "Build the issue.\n"+build, true)
	code, out, _ := w.run("prompts", "diff", "run/build")
	if code != 0 || !strings.HasPrefix(out, "--- abox's default of run/build\n+++ <ROOT>/home/tester/.abox/prompts/run/build.md\n@@ ") ||
		!strings.Contains(out, "\n+"+strings.TrimSuffix(build, "\n")+"\n") {
		t.Errorf("diff: exit %d\n%s", code, out)
	}
	code, out, _ = w.run("prompts", "diff", "--change", "run/build")
	if code != 0 || !strings.HasPrefix(out, "--- <ROOT>/home/tester/.abox/prompts/base/run/build.md\n+++ abox's default of run/build\n@@ ") ||
		!strings.Contains(out, "\n-Build the issue.\n") {
		t.Errorf("change: exit %d\n%s", code, out)
	}
	if code, out, _ = w.run("prompts", "diff", "--json", "--change", "run/build"); code != 0 {
		t.Fatalf("json: exit %d", code)
	}
	var d adminfiles.Diffed
	if err := json.Unmarshal([]byte(out), &d); err != nil || !d.Change || d.Name != "run/build" || len(d.Diff) < 3 || d.Note == "" {
		t.Errorf("json %v: %+v", err, d)
	}
	w.mine("agent/reviewer", "Review it.\n", "", false)
	if code, _, errOut := w.run("prompts", "diff", "--change", "agent/reviewer"); code != 1 || !strings.Contains(errOut, "agent/reviewer has no base") {
		t.Errorf("no base: exit %d %q", code, errOut)
	}
}

// An applied edit backs up the previous override, bases on the current default, and writes one audit line.
func TestEditApplies(t *testing.T) {
	w := newWorld(t)
	w.edits = []func(string){func(p string) { w.write(p, build, 0o600) }}
	w.h.Prompt.Answers = []string{"y"}
	code, out, errOut := w.run("prompts", "edit", "run/build")
	draft := filepath.Join(w.home, ".abox", "drafts", "prompts", "run-build.md")
	if code != 0 || !warnsOnly(errOut) || w.runs != 1 || len(w.editor) != 1 || w.editor[0] != draft ||
		!strings.Contains(errOut, "abox: warning: run/build: the agent will no longer see the base branch: {{BASE}}\n") {
		t.Fatalf("exit %d %q, applies %d, editor %q", code, errOut, w.runs, w.editor)
	}
	if !strings.Contains(out, "+++ <ROOT>/home/tester/.abox/prompts/run/build.md") || !strings.HasSuffix(out, "run/build is yours: applied\n") {
		t.Errorf("out:\n%s", out)
	}
	if q := w.h.Prompt.Questions; len(q) != 1 || q[0] != "Apply these changes? [Y/n] " {
		t.Errorf("questions %q", q)
	}
	if read(filepath.Join(w.src, "run", "build.md")) != build || read(filepath.Join(w.src, "base", "run", "build.md")) != w.def("run/build") ||
		read(filepath.Join(w.dep, "run", "build.md")) != build || read(draft) != "<missing>" {
		t.Error("the override, its base, the deployed copy or the draft")
	}
	if info, err := os.Stat(filepath.Join(w.src, "run", "build.md")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info)
	}
	added, removed := adminfiles.LineCounts([]byte(w.def("run/build")), []byte(build))
	want := [][3]any{{"prompts.edit", "ok", map[string]any{"name": "run/build", "added": float64(added), "removed": float64(removed)}}}
	if got := w.trail(); !reflect.DeepEqual(got, want) {
		t.Errorf("the trail:\n got %v\nwant %v", got, want)
	}

	w.edits = []func(string){func(p string) {
		if read(p) != build {
			t.Errorf("the editor got %q", read(p))
		}
		w.write(p, "Build {{ISSUE_JSON}}.\n", 0o600)
	}}
	w.h.Prompt.Answers = []string{""}
	w.clock = w.clock.Add(time.Minute)
	if code, _, errOut := w.run("prompts", "edit", "--yes", "run/build"); code != 0 || !warnsOnly(errOut) || len(w.h.Prompt.Questions) != 1 {
		t.Fatalf("again: exit %d %q, questions %q", code, errOut, w.h.Prompt.Questions)
	}
	code, out, _ = w.run("prompts", "backups", "run/build")
	if code != 0 || out != "STAMP                 BYTES  BASE\n20261110T120100.000Z  "+strconv.Itoa(len(build))+"     yes\nabox prompts restore run/build STAMP puts one back\n" {
		t.Errorf("backups: exit %d\n%s", code, out)
	}
}

func TestEditNoChange(t *testing.T) {
	w := newWorld(t)
	code, out, errOut := w.run("prompts", "edit", "agent/lead")
	if code != 0 || errOut != "" || out != "no change: agent/lead is as it was\n" || w.runs != 0 || len(w.h.Prompt.Questions) != 0 {
		t.Errorf("exit %d %q %q", code, out, errOut)
	}
	if len(w.editor) != 1 || strings.HasPrefix(w.def("agent/lead"), "---") || read(w.editor[0]) != "<missing>" {
		t.Errorf("editor %q", w.editor)
	}
}

func TestEditInvalid(t *testing.T) {
	w := newWorld(t)
	w.edits = []func(string){
		func(p string) { w.write(p, "Build {{TEST}}.\n", 0o600) },
		func(p string) { w.write(p, build, 0o600) },
	}
	w.h.Prompt.Answers = []string{"e", "y"}
	code, out, errOut := w.run("prompts", "edit", "run/build")
	if code != 0 || !strings.Contains(errOut, "<ROOT>/home/tester/.abox/prompts/run/build.md") || !strings.Contains(errOut, "{{TEST}} is not a placeholder of run/build") ||
		strings.Contains(errOut, "abox-prompts-plan") || !strings.HasSuffix(out, "run/build is yours: applied\n") || len(w.editor) != 2 || w.runs != 1 {
		t.Errorf("edit again: exit %d %q %q, editor %q", code, out, errOut, w.editor)
	}
	if q := w.h.Prompt.Questions; !reflect.DeepEqual(q, []string{"Edit the text again or discard your changes? [E/d] ", "Apply these changes? [Y/n] "}) {
		t.Errorf("questions %q", q)
	}

	w = newWorld(t)
	w.edits = []func(string){func(p string) { w.write(p, "Build {{TEST}}.\n", 0o600) }}
	w.h.Prompt.Answers = []string{"d"}
	code, out, _ = w.run("prompts", "edit", "run/build")
	if code != 0 || out != "discarded: run/build is as it was\n" || w.runs != 0 || read(filepath.Join(w.src, "run", "build.md")) != "<missing>" ||
		read(filepath.Join(w.home, ".abox", "drafts", "prompts", "run-build.md")) != "<missing>" {
		t.Errorf("discard: exit %d %q", code, out)
	}
	if got := w.trail(); len(got) != 0 {
		t.Errorf("a line of no apply: %v", got)
	}
}

func TestEditDeclinedKeepsTheDraft(t *testing.T) {
	w := newWorld(t)
	draft := filepath.Join(w.home, ".abox", "drafts", "prompts", "run-build.md")
	w.edits = []func(string){func(p string) { w.write(p, build, 0o600) }}
	w.h.Prompt.Answers = []string{"n"}
	code, out, _ := w.run("prompts", "edit", "run/build")
	if code != 0 || out == "" || !strings.HasSuffix(out, "the change was not applied. Your text is kept in "+strings.ReplaceAll(draft, w.root, "<ROOT>")+". Run sudo abox prompts edit run/build to open it again\n") ||
		w.runs != 0 || read(draft) != build || read(filepath.Join(w.src, "run", "build.md")) != "<missing>" {
		t.Fatalf("declined: exit %d %q", code, out)
	}
	w.edits = []func(string){func(p string) {
		if read(p) != build {
			t.Errorf("reopened %q", read(p))
		}
	}}
	w.h.Prompt.Answers = []string{"", "y"}
	if code, out, errOut := w.run("prompts", "edit", "run/build"); code != 0 || !strings.HasSuffix(out, "applied\n") || !warnsOnly(errOut) {
		t.Errorf("reopen: exit %d %q %q", code, out, errOut)
	}
	if q := w.h.Prompt.Questions; len(q) != 3 || !strings.HasPrefix(q[1], "Your text of run/build that was not applied is in ") {
		t.Errorf("questions %q", q)
	}
	w.write(draft, "Build {{TEST}}.\n", 0o600)
	w.edits = []func(string){func(p string) {
		if read(p) != build {
			t.Errorf("start over %q", read(p))
		}
	}}
	w.h.Prompt.Answers = []string{"s"}
	if code, out, _ := w.run("prompts", "edit", "run/build"); code != 0 || out != "no change: run/build is as it was\n" {
		t.Errorf("start over: exit %d %q", code, out)
	}
}

func TestResetKeepRestore(t *testing.T) {
	w := newWorld(t)
	if code, out, _ := w.run("prompts", "reset", "run/build"); code != 0 || out != "run/build is abox's default already\n" || w.runs != 0 {
		t.Errorf("reset nothing: exit %d %q", code, out)
	}
	if code, _, errOut := w.run("prompts", "keep", "run/build"); code != 1 || errOut != "abox: run/build is abox's default, so there is nothing of yours to keep\n" {
		t.Errorf("keep nothing: exit %d %q", code, errOut)
	}
	w.mine("run/build", build, "an older default\n", true)

	code, out, errOut := w.run("prompts", "keep", "run/build")
	if code != 0 || !warnsOnly(errOut) || !strings.HasSuffix(out, "run/build is yours, written against abox's current default\n") || len(w.h.Prompt.Questions) != 0 ||
		read(filepath.Join(w.src, "base", "run", "build.md")) != w.def("run/build") || read(filepath.Join(w.src, "run", "build.md")) != build {
		t.Fatalf("keep: exit %d %q %q", code, out, errOut)
	}
	if code, out, _ := w.run("prompts", "keep", "run/build"); code != 0 || out != "run/build is written against abox's current default already\n" {
		t.Errorf("keep again: exit %d %q", code, out)
	}

	w.clock = w.clock.Add(time.Minute)
	w.h.Prompt.Answers = []string{"n"}
	if code, out, _ := w.run("prompts", "reset", "run/build"); code != 0 || !strings.HasSuffix(out, "not applied\n") || read(filepath.Join(w.src, "run", "build.md")) != build {
		t.Errorf("reset declined: exit %d %q", code, out)
	}
	code, out, _ = w.run("prompts", "reset", "--yes", "run/build")
	if code != 0 || !strings.HasSuffix(out, "run/build is abox's default again. Yours is kept as a backup. Run sudo abox prompts backups run/build to see it\n") ||
		read(filepath.Join(w.src, "run", "build.md")) != "<missing>" || read(filepath.Join(w.src, "base", "run", "build.md")) != "<missing>" ||
		read(filepath.Join(w.dep, "run", "build.md")) != "<missing>" {
		t.Fatalf("reset: exit %d %q", code, out)
	}

	if code, out, _ = w.run("prompts", "backups", "--json", "run/build"); code != 0 {
		t.Fatalf("backups: exit %d", code)
	}
	var b adminfiles.BackupList
	if err := json.Unmarshal([]byte(out), &b); err != nil || len(b.Backups) != 2 {
		t.Fatalf("backups %v: %+v", err, b)
	}
	older := b.Backups[1].Stamp // the one keep kept: the override against the older default
	w.h.Prompt.Answers = []string{"y"}
	code, out, _ = w.run("prompts", "restore", "run/build", older)
	if code != 0 || !strings.HasSuffix(out, "run/build is the backup "+older+" again\n") ||
		read(filepath.Join(w.src, "run", "build.md")) != build || read(filepath.Join(w.src, "base", "run", "build.md")) != "an older default\n" {
		t.Errorf("restore: exit %d %q", code, out)
	}
	if code, _, errOut := w.run("prompts", "restore", "run/build", "yesterday"); code != 1 || !strings.Contains(errOut, `"yesterday" is not a backup stamp`) {
		t.Errorf("a bad stamp: exit %d %q", code, errOut)
	}

	def := w.def("run/build")
	a, r := adminfiles.LineCounts([]byte(build), []byte(def))
	ra, rr := adminfiles.LineCounts([]byte(def), []byte(build))
	want := [][3]any{
		{"prompts.keep", "ok", map[string]any{"name": "run/build", "added": 0.0, "removed": 0.0}},
		{"prompts.reset", "ok", map[string]any{"name": "run/build", "added": float64(a), "removed": float64(r)}},
		{"prompts.restore", "ok", map[string]any{"name": "run/build", "added": float64(ra), "removed": float64(rr), "stamp": older}},
	}
	if got := w.trail(); !reflect.DeepEqual(got, want) {
		t.Errorf("the trail:\n got %v\nwant %v", got, want)
	}
}

func TestEditFailedApply(t *testing.T) {
	w := newWorld(t)
	defer prompts.SetApply(func(_ context.Context, b *apply.Box, _ string) error {
		b.Started = true
		return apply.ErrSaid
	})()
	w.edits = []func(string){func(p string) { w.write(p, build, 0o600) }}
	code, _, errOut := w.run("prompts", "edit", "--yes", "run/build")
	draft := filepath.Join(w.home, ".abox", "drafts", "prompts", "run-build.md")
	if code != 1 || !strings.Contains(errOut, "abox: the change was not applied. Your text is kept in ") || read(draft) != build {
		t.Errorf("exit %d %q", code, errOut)
	}
	if got := w.trail(); len(got) != 1 || got[0][0] != "prompts.edit" || got[0][1] != "failed" {
		t.Errorf("the trail %v", got)
	}
}

func TestPromptsVerbsRunOnABox(t *testing.T) {
	h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
	reg := cli.NewRegistry()
	prompts.Register(reg, nil)
	if code := h.Run(reg, "prompts", "list"); code != 1 || !strings.Contains(h.Err.String(), `"prompts list" runs on a box`) {
		t.Errorf("exit %d %q", code, h.Err.String())
	}
}

// warnsOnly: errOut holds at most the check's warnings (a text missing some of the default's placeholders).
func warnsOnly(errOut string) bool {
	for _, l := range strings.Split(strings.TrimSuffix(errOut, "\n"), "\n") {
		if l != "" && !strings.HasPrefix(l, "abox: warning: ") {
			return false
		}
	}
	return true
}
