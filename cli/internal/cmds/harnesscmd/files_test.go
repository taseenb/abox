package harnesscmd_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/harnesscmd"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The admin tree is the manifest's admin block. The stub harness declares one kind (note: .md), a skeleton and a
// checking render; no core file names it. new starts from the skeleton, edit shows the render's problem and offers to
// edit again, remove deletes; the alias word runs the same verbs.

type filesWorld struct {
	t     *testing.T
	root  string
	src   string // ~tester/.abox/stubharness
	h     *clitest.Harness
	edits []func(path string)
}

func newFilesWorld(t *testing.T) *filesWorld {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	clitest.ActiveHarness(t, root, clitest.StubH, "abox-stubharness-agent.service")
	home := filepath.Join(root, "home", "tester")
	w := &filesWorld{t: t, root: root, src: filepath.Join(home, ".abox", "stubharness")}
	w.write(filepath.Join(home, ".abox", "config.json"), "{}\n")
	// the stub's folder in the box's tree: its manifest, its entry (render), its skeleton
	stub := filepath.Join("..", "..", "ext", "testdata", "stubharness", "stubharness")
	for _, rel := range []string{"extension.json", "icon.png", "main.ts", "src/server.ts", "bin/stub-auth", "skeletons/note.md"} {
		data, err := os.ReadFile(filepath.Join(stub, rel))
		if err != nil {
			t.Fatal(err)
		}
		w.write(filepath.Join(root, "opt", "abox", "extensions", "stubharness", rel), string(data))
	}
	// the release's runner, which runs the stub's render for real (clitest's RealRender)
	runner, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "runner"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(runner, filepath.Join(root, "opt", "abox", "runner")); err != nil {
		t.Fatal(err)
	}
	w.h = clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester", "PATH": "/usr/bin:/bin",
		"EDITOR": "ed-stub", "USER": "tester"})
	w.h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + home + ":/bin/bash\n")
	w.h.Runner.On("getent", "group", "1000").Prints("tester:x:1000:\n")
	w.h.Runner.On("ed-stub").Responds(func(c sys.Cmd) sys.Result {
		if len(w.edits) > 0 {
			edit := w.edits[0]
			w.edits = w.edits[1:]
			edit(c.Args[len(c.Args)-1])
		}
		return sys.Result{}
	})
	w.h.Runner.On("sudo")
	return w
}

func (w *filesWorld) write(path, content string) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *filesWorld) run(args ...string) (int, string, string) {
	w.t.Helper()
	w.h.Out.Reset()
	w.h.Err.Reset()
	reg := cli.NewRegistry()
	harnesscmd.Register(reg)
	code := w.h.Run(reg, args...)
	norm := func(s string) string { return strings.ReplaceAll(s, w.root, "<ROOT>") }
	return code, norm(w.h.Out.String()), norm(w.h.Err.String())
}

func TestTheStubsAdminTreeNewEditRemove(t *testing.T) {
	w := newFilesWorld(t)
	note := filepath.Join(w.src, "notes", "hello.md")

	// new: the skeleton, {{name}} filled, then config sync
	code, _, errOut := w.run("harness", "files", "new", "note", "hello")
	if data, _ := os.ReadFile(note); code != 0 || string(data) != "---\ntitle: hello\n---\n\nWhat hello says.\n" {
		t.Fatalf("new: exit %d %q, file %q", code, errOut, data)
	}
	if !w.h.Runner.Called("sudo abox config sync") {
		t.Fatal("new: not applied")
	}
	if code, _, errOut := w.run("harness", "files", "new", "note", "hello"); code == 0 || !strings.Contains(errOut, "abox harness files edit note hello") {
		t.Errorf("new twice: exit %d %q", code, errOut)
	}
	if code, _, errOut := w.run("harness", "files", "new", "memo", "x"); code == 0 || !strings.Contains(errOut, `"memo" is not a kind. It takes note NAME`) {
		t.Errorf("an unknown kind: exit %d %q", code, errOut)
	}

	// edit: the title removed is the render's problem, shown; discard puts it back
	w.edits = []func(string){func(p string) { w.write(p, "no title\n") }}
	w.h.Prompt.Answers = []string{"d"}
	code, out, errOut := w.run("harness", "files", "edit", "note", "hello")
	if code != 0 || !strings.Contains(errOut, "notes/hello.md: a note needs a title line") || !strings.Contains(out, "discarded") {
		t.Fatalf("edit: exit %d\n%s\n%s", code, out, errOut)
	}
	if data, _ := os.ReadFile(note); !strings.Contains(string(data), "title: hello") {
		t.Fatalf("edit: not discarded: %q", data)
	}

	// files: the piece, not applied yet
	code, out, _ = w.run("harness", "files")
	if code != 0 || !strings.Contains(out, "note  hello    you          not applied (new)") {
		t.Errorf("files: exit %d\n%s", code, out)
	}

	// remove, by the alias word (abox stubh files remove, as the client sends it)
	w.h.Prompt.Answers = []string{"y"}
	code, out, errOut = w.run("harness", "files", "--alias", "stubh", "remove", "note", "hello")
	if _, err := os.Stat(note); code != 0 || err == nil || !strings.Contains(out, "removed note hello") {
		t.Fatalf("remove: exit %d %q %q", code, out, errOut)
	}
	if code, _, errOut := w.run("harness", "files", "--alias", "stubh", "edit", "note", "hello"); code == 0 || !strings.Contains(errOut, "abox stubh files new note hello") {
		t.Errorf("edit of a removed note: exit %d %q", code, errOut)
	}
	// the alias opens no session: the visible verb does, after the person's identity
	if code, _, errOut := w.run("harness", "alias", "stubh", "acme/web"); code == 0 ||
		!strings.Contains(errOut, "unknown command: harness alias stubh acme/web. Run abox stubh acme/web to open a session") {
		t.Errorf("the alias's session form: exit %d %q", code, errOut)
	}
}

// A kind of two extensions (remove deletes both), a one-file kind (edit takes no name, starts empty; new refuses it),
// and the harness's own answers from its render: its piece in the listing, a reserved name and a hint, both refused
// before the editor.
func TestTheStubsAdminAnswerAndItsKinds(t *testing.T) {
	w := newFilesWorld(t)
	opened := 0
	w.edits = nil
	code, out, _ := w.run("harness", "files")
	if code != 0 || !strings.Contains(out, "note  welcome  stubharness  -") || !strings.Contains(out, "none of yours yet. Run abox harness files new note NAME") {
		t.Errorf("files: exit %d\n%s", code, out)
	}
	for args, want := range map[string]string{
		"new note welcome":  "the note name welcome is reserved by abox or Stub harness. Choose another name",
		"edit note welcome": "the note name welcome is reserved",
		"new page x":        "the stub keeps no pages: write a note",
		"new index":         "harness files new takes note NAME",
		"new index x":       `"index" is not a kind. It takes note NAME`,
		"edit":              "harness files edit takes note NAME, or index",
	} {
		w.edits = []func(string){func(string) { opened++ }}
		if code, _, errOut := w.run(append([]string{"harness", "files"}, strings.Fields(args)...)...); code == 0 || !strings.Contains(errOut, want) {
			t.Errorf("%s: exit %d %q", args, code, errOut)
		}
	}
	if opened != 0 {
		t.Errorf("an editor opened %d times on a refusal", opened)
	}
	// edit index: no name, started empty, then config sync
	w.edits = []func(string){func(p string) { w.write(p, "# index\n") }}
	if code, _, errOut := w.run("harness", "files", "edit", "index"); code != 0 || !w.h.Runner.Called("sudo abox config sync") {
		t.Fatalf("edit index: exit %d %q", code, errOut)
	}
	if data, _ := os.ReadFile(filepath.Join(w.src, "index.md")); string(data) != "# index\n" {
		t.Errorf("index.md: %q", data)
	}
	// a note in both extensions: one piece, edit opens the first's, remove deletes both
	w.write(filepath.Join(w.src, "notes", "two.md"), "title: two\n")
	w.write(filepath.Join(w.src, "notes", "two.txt"), "title: two\n")
	if code, out, _ := w.run("harness", "files"); code != 0 || strings.Count(out, " two ") != 1 {
		t.Errorf("files: exit %d\n%s", code, out)
	}
	w.h.Prompt.Answers = []string{"y"}
	if code, out, errOut := w.run("harness", "files", "remove", "note", "two"); code != 0 || !strings.Contains(out, "removed note two") {
		t.Fatalf("remove: exit %d %q %q", code, out, errOut)
	}
	for _, f := range []string{"two.md", "two.txt"} {
		if _, err := os.Stat(filepath.Join(w.src, "notes", f)); err == nil {
			t.Errorf("%s left", f)
		}
	}
}

// The editor checks the tree as the apply does, smoke included: a note the smoke refuses is shown at edit time, discard
// removes it, and files lists the problem of one left in the tree.
func TestTheEditorRunsTheHarnesssSmoke(t *testing.T) {
	w := newFilesWorld(t)
	note := filepath.Join(w.src, "notes", "bad.md")
	w.edits = []func(string){func(p string) { w.write(p, "title: bad\nsmoke: refuse\n") }}
	w.h.Prompt.Answers = []string{"d"}
	code, out, errOut := w.run("harness", "files", "new", "note", "bad")
	if code != 0 || !strings.Contains(errOut, "stub.json: refused by the smoke") || !strings.Contains(out, "discarded") {
		t.Fatalf("new: exit %d\n%s\n%s", code, out, errOut)
	}
	if _, err := os.Stat(note); err == nil {
		t.Error("the refused note was kept")
	}
	if w.h.Runner.Called("sudo abox config sync") {
		t.Error("the refused note was applied")
	}
	w.write(note, "title: bad\nsmoke: refuse\n")
	if code, out, _ := w.run("harness", "files"); code != 0 || !strings.Contains(out, "stub.json: refused by the smoke") {
		t.Errorf("files: exit %d\n%s", code, out)
	}
}
