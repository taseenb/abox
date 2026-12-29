package harnesscmd_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/harnesscmd"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The pin of the admin tree verbs replayed through the OpenCode alias: each scenario's whole transcript (command, exit
// code, stdout, stderr, questions, whether config sync ran, files left) in cli/testdata/opencode-cli/.
func TestTranscripts(t *testing.T) {
	type scenario struct {
		name    string
		setup   func(w *world)
		args    []string
		answers []string
		edits   []func(string)
		files   []string // under ~/.abox/opencode, shown after the run
	}
	headers := func(p string) {
		_ = os.WriteFile(p, []byte(`{"mcp": {"servers": {"docs": {"type": "remote", "url": "https://x", "headers": {}}}}}`), 0o644)
	}
	for _, s := range []scenario{
		{name: "list-abox", args: []string{"list"}},
		{name: "list-yours", args: []string{"list"}, setup: func(w *world) {
			w.write(filepath.Join(w.src, "agents", "docs.md"), agentDocs)
			w.write(filepath.Join(w.dep, "agents", "docs.md"), agentDocs)
			w.write(filepath.Join(w.src, "commands", "review.md"), commandCheck)
			w.write(filepath.Join(w.src, "commands", "ship.md"), "---\ndescription: ships\n---\nShip $ARGUMENTS\n")
			w.write(filepath.Join(w.dep, "commands", "ship.md"), "---\ndescription: ships it\n---\nShip $ARGUMENTS\n")
			w.write(filepath.Join(w.dep, "plugins", "old.js"), "export default { id: \"old\", setup: async () => ({}) }\n")
			w.write(filepath.Join(w.src, "opencode.jsonc"), mcpConfig)
		}},
		{name: "list-yours-json", args: []string{"list", "--json"}, setup: func(w *world) {
			w.write(filepath.Join(w.src, "agents", "docs.md"), agentDocs)
			w.write(filepath.Join(w.src, "opencode.jsonc"), mcpConfig)
		}},
		{name: "list-problems", args: []string{"list"}, setup: func(w *world) {
			w.write(filepath.Join(w.src, "agents", "docs.md"), "---\ndescription: d\ntools: {}\n---\nx\n")
			w.write(filepath.Join(w.src, "agents", "lead.md"), agentDocs)
		}},
		{name: "list-args", args: []string{"list", "x"}},
		{name: "new-agent", args: []string{"new", "agent", "review"}, files: []string{"agents/review.md"}},
		{name: "new-command", args: []string{"new", "command", "review"}, files: []string{"commands/review.md"}},
		{name: "new-again", args: []string{"new", "agent", "docs"}, setup: func(w *world) { w.write(filepath.Join(w.src, "agents", "docs.md"), agentDocs) }},
		{name: "new-reserved", args: []string{"new", "agent", "lead"}},
		{name: "new-skill", args: []string{"new", "skill", "review"}},
		{name: "new-bad-name", args: []string{"new", "agent", "Review"}},
		{name: "new-bad-kind", args: []string{"new", "config", "x"}},
		{name: "new-plugin", args: []string{"new", "plugin", "notify"}, files: []string{"plugins/notify.js"}},
		{name: "new-no-name", args: []string{"new", "agent"}},
		{name: "new-refused-edit", args: []string{"new", "agent", "review"}, answers: []string{"d"},
			edits: []func(string){func(p string) { _ = os.WriteFile(p, []byte("---\ndescription: d\ntools: {}\n---\nx\n"), 0o644) }},
			files: []string{"agents/review.md"}},
		{name: "edit-discard", args: []string{"edit", "agent", "docs"}, answers: []string{"d"}, files: []string{"agents/docs.md"},
			setup: func(w *world) { w.write(filepath.Join(w.src, "agents", "docs.md"), agentDocs) },
			edits: []func(string){func(p string) { _ = os.WriteFile(p, []byte("---\ndescription: d\npermission: {}\n---\nx\n"), 0o644) }}},
		{name: "edit-fixed", args: []string{"edit", "agent", "docs"}, answers: []string{"e"}, files: []string{"agents/docs.md"},
			setup: func(w *world) { w.write(filepath.Join(w.src, "agents", "docs.md"), agentDocs) },
			edits: []func(string){
				func(p string) { _ = os.WriteFile(p, []byte("---\ndescription: d\npermission: {}\n---\nx\n"), 0o644) },
				func(p string) { _ = os.WriteFile(p, []byte("---\ndescription: d2\n---\nx\n"), 0o644) },
			}},
		{name: "edit-changed", args: []string{"edit", "command", "review"}, files: []string{"commands/review.md"},
			setup: func(w *world) { w.write(filepath.Join(w.src, "commands", "review.md"), commandCheck) },
			edits: []func(string){func(p string) { _ = os.WriteFile(p, []byte(commandCheck+"More.\n"), 0o644) }}},
		{name: "edit-unchanged", args: []string{"edit", "command", "review"}, files: []string{"commands/review.md"},
			setup: func(w *world) { w.write(filepath.Join(w.src, "commands", "review.md"), commandCheck) }},
		{name: "edit-missing", args: []string{"edit", "command", "nope"}},
		{name: "edit-plugin-new", args: []string{"edit", "plugin", "notify"}, files: []string{"plugins/notify.js"}},
		{name: "edit-plugin-ts", args: []string{"edit", "plugin", "notify"}, files: []string{"plugins/notify.ts"},
			setup: func(w *world) {
				w.write(filepath.Join(w.src, "plugins", "notify.ts"), "export default { id: \"notify\", setup: async () => ({}) }\n")
			}},
		{name: "edit-config-new", args: []string{"edit", "config"}, files: []string{"opencode.jsonc"}},
		{name: "edit-config-headers", args: []string{"edit", "config"}, answers: []string{"d"}, files: []string{"opencode.jsonc"},
			setup: func(w *world) { w.write(filepath.Join(w.src, "opencode.jsonc"), mcpConfig) }, edits: []func(string){headers}},
		{name: "remove-command", args: []string{"remove", "command", "review"}, answers: []string{"y"}, files: []string{"commands/review.md"},
			setup: func(w *world) { w.write(filepath.Join(w.src, "commands", "review.md"), commandCheck) }},
		{name: "remove-declined", args: []string{"remove", "command", "review"}, answers: []string{"n"}, files: []string{"commands/review.md"},
			setup: func(w *world) { w.write(filepath.Join(w.src, "commands", "review.md"), commandCheck) }},
		{name: "remove-plugin-both", args: []string{"remove", "plugin", "notify"}, answers: []string{"y"},
			files: []string{"plugins/notify.js", "plugins/notify.ts"},
			setup: func(w *world) {
				w.write(filepath.Join(w.src, "plugins", "notify.js"), "x\n")
				w.write(filepath.Join(w.src, "plugins", "notify.ts"), "x\n")
			}},
		{name: "remove-missing", args: []string{"remove", "agent", "lead"}},
	} {
		t.Run(s.name, func(t *testing.T) {
			w := newWorld(t)
			if s.setup != nil {
				s.setup(w)
			}
			w.edits = s.edits
			w.h.Prompt.Answers = s.answers
			code, out, errOut := w.run(append([]string{"opencode", "files"}, s.args...)...)
			var b strings.Builder
			fmt.Fprintf(&b, "$ abox opencode files %s\nexit %d\nconfig sync: %v\n", strings.Join(s.args, " "), code, w.applied())
			norm := func(x string) string { return strings.ReplaceAll(x, w.root, "<ROOT>") }
			var opened []string
			for _, p := range w.editor {
				opened = append(opened, norm(p))
			}
			fmt.Fprintf(&b, "editor: %q\nquestions: %q\n--- stdout\n%s--- stderr\n%s", opened, normAll(w.h.Prompt.Questions, norm), out, errOut)
			for _, f := range s.files {
				fmt.Fprintf(&b, "--- file %s\n%s", f, w.read(filepath.Join(w.src, filepath.FromSlash(f))))
			}
			clitest.Golden(t, filepath.Join("..", "..", "..", "..", "..", "testdata", "opencode-cli", s.name+".txt"), b.String())
		})
	}
}

func normAll(in []string, norm func(string) string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		out = append(out, norm(s))
	}
	return out
}

// world: an OpenCode box (its render run for real), abox's roles, the Hindsight plugin, the admin tester (tree
// ~/.abox/opencode) and EDITOR=ed-stub, which applies each edit in turn.
type world struct {
	t      *testing.T
	root   string
	src    string // ~tester/.abox/opencode
	dep    string // /etc/abox/opencode-admin
	h      *clitest.Harness
	edits  []func(path string)
	editor []string // the files the editor opened
}

func newWorld(t *testing.T) *world {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	clitest.ActiveHarness(t, root, clitest.ReleaseHarness("opencode"), "abox-opencode.service")
	clitest.WithHarness(t, root, "opencode")
	home := filepath.Join(root, "home", "tester")
	w := &world{t: t, root: root, src: filepath.Join(home, ".abox", "opencode"), dep: filepath.Join(root, "etc", "abox", "opencode-admin")}
	w.write(filepath.Join(home, ".abox", "config.json"), "{}\n")
	// two of the release's roles, its agents' AGENTS.md and its session text
	for _, rel := range []string{"roles/lead.md", "roles/builder.md", "agents/AGENTS.md", "session/AGENTS.md"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "config", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		w.write(filepath.Join(root, "opt", "abox", "config", filepath.FromSlash(rel)), string(data))
	}
	// the release's runner: the harness's render runs for real (its secret scanner is the runner's)
	runner, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "runner"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(runner, filepath.Join(root, "opt", "abox", "runner")); err != nil {
		t.Fatal(err)
	}
	// an installed extension's OpenCode plugin, its shim named by its record
	w.write(filepath.Join(root, "etc", "abox", "opencode", "plugins", "hindsight-opencode2.js"), "shim\n")
	w.write(filepath.Join(root, "etc", "abox", "instance.json"), `{"schema":"abox/instance@1","schema_version":1,"extensions":{"opencode":`+
		string(clitest.HarnessRecord(t, clitest.ReleaseHarness("opencode")))+`,"hindsight":`+
		`{"v":3,"origin":"abox","version":"2.0.0","status":"installed","journal":[{"n":1,"kind":"plugin","key":"hindsight-opencode2","data":{"sha256":"aaaa","dir":"~/.hindsight/coding-agents"},"undo":"remove","gen":1}]}}}`+"\n")
	w.h = clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester", "PATH": "/usr/bin:/bin",
		"EDITOR": "ed-stub", "USER": "tester"})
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
	w.h.Runner.On("sudo")
	return w
}

func (w *world) write(path, content string) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) read(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return "<missing>"
	}
	return string(data)
}

func (w *world) run(args ...string) (int, string, string) {
	w.t.Helper()
	reg := cli.NewRegistry()
	harnesscmd.Register(reg)
	code := w.h.Run(reg, args...)
	norm := func(s string) string { return strings.ReplaceAll(s, w.root, "<ROOT>") }
	return code, norm(w.h.Out.String()), norm(w.h.Err.String())
}

func (w *world) applied() bool { return w.h.Runner.Called("sudo abox config sync") }

const (
	agentDocs    = "---\ndescription: writes docs\nmode: subagent\n---\nWrite docs.\n"
	commandCheck = "---\ndescription: reviews a change\n---\nReview $ARGUMENTS\n"
	mcpConfig    = "{\n  // the docs server\n  \"mcp\": {\"servers\": {\"docs\": {\"type\": \"remote\", \"url\": \"https://mcp.example.com\"}}}\n}\n"
)

// The alias word with help shows the session form, then its verbs.
func TestTheAliasHelpShowsTheSessionThenItsVerbs(t *testing.T) {
	w := newWorld(t)
	for args, want := range map[string]int{"opencode help": 0, "opencode --help": 0, "opencode -h": 0} {
		w.h.Out.Reset()
		w.h.Err.Reset()
		code, out, errOut := w.run(strings.Fields(args)...)
		if code != want || errOut != "" || !strings.HasPrefix(out, "usage: abox opencode [OWNER/REPO|PROJECT] [FLAGS]\n") ||
			!strings.Contains(out, "edit") || !strings.Contains(out, "files") {
			t.Errorf("%v: exit %d\n%s\n%s", args, code, out, errOut)
		}
	}
}

// An alias verb with -h prints that verb's help, nothing sent to a box.
func TestAnAliasVerbsHelpIsItsCommandsHelp(t *testing.T) {
	w := newWorld(t)
	for _, args := range []string{"opencode login --help", "opencode login -h", "opencode status --help",
		"opencode files -h", "opencode files --help"} {
		w.h.Out.Reset()
		w.h.Err.Reset()
		verb := strings.Fields(args)[1]
		code, out, errOut := w.run(strings.Fields(args)...)
		if code != 0 || errOut != "" || !strings.Contains(out, "usage: abox opencode "+verb) || !strings.Contains(out, "-h, --help") {
			t.Errorf("%v: exit %d\n%s\n%s", args, code, out, errOut)
		}
	}
}

// Beside a default that keeps no admin files (Claude), harness files takes the tree of the harness that does; --harness
// and the alias name it, and --harness names one that keeps none.
func TestFilesTakesTheTreeOfAHarnessBesideTheDefault(t *testing.T) {
	w := newWorld(t)
	clitest.TwoHarnesses(t, w.root, clitest.ReleaseHarness("claude-code"), clitest.ReleaseHarness("opencode"))
	clitest.WithHarness(t, w.root, "claude-code")
	w.write(filepath.Join(w.src, "agents", "docs.md"), agentDocs)
	for _, args := range [][]string{{"harness", "files"}, {"harness", "files", "list", "--harness", "opencode"}, {"opencode", "files"}} {
		if code, out, errOut := w.run(args...); code != 0 || !strings.Contains(out, "docs") {
			t.Errorf("%v: exit %d\n%s\n%s", args, code, out, errOut)
		}
	}
	if code, _, errOut := w.run("harness", "files", "--harness", "claude"); code != 1 || !strings.Contains(errOut, "claude-code keeps no admin files") {
		t.Errorf("--harness claude: exit %d\n%s", code, errOut)
	}
	if code, _, errOut := w.run("opencode", "files", "--harness", "opencode"); code != 2 || !strings.Contains(errOut, "abox opencode files takes no --harness") {
		t.Errorf("alias with --harness: exit %d\n%s", code, errOut)
	}
}
