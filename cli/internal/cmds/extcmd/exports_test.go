package extcmd

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/exttree"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

const entryExtension = `{"id": "hi", "version": "1.0.0", "name": "Hi", "description": "An entry.", "icon": "icon.png",
  "ops": {"hello": {"summary": "Say hello"}, "bye": {"summary": "Say bye"}}}`

const entryMain = "export const ops = { hello: () => 'hi' };\n"

func marked(answer string) func(sys.Cmd) sys.Result {
	return func(c sys.Cmd) sys.Result {
		mark, _ := io.ReadAll(c.Stdin)
		return sys.Result{Stdout: []byte("imported\n" + strings.TrimSpace(string(mark)) + " " + answer + "\n")}
	}
}

func entryFolder(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "hi")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"extension.json": entryExtension, "main.ts": entryMain, "icon.png": string(ext.PlaceholderIcon())} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// validate names declared but unexported names when Node 26 imports the entry; without it the box checks.
func TestValidateChecksTheEntrysExports(t *testing.T) {
	t.Parallel()
	dir := entryFolder(t)
	for _, c := range []struct {
		node    func(r *clitest.Harness)
		code    int
		want    string
		notWant string
	}{
		{func(h *clitest.Harness) { h.Runner.On("node").Responds(marked(`{"exports": {"op": ["hello"]}}`)) }, 1, `main.ts exports no op "bye"`, `"hello"`},
		{func(h *clitest.Harness) {
			h.Runner.On("node").Responds(marked(`{"exports": {"op": ["hello", "bye"]}}`))
		}, 0, "ok hi 1.0.0", "exports no"},
		{func(h *clitest.Harness) { h.Runner.On("node").Responds(marked(`{"node": "22.12.0"}`)) }, 0, "note: the entry's exports are checked on the box", "exports no"},
		{func(h *clitest.Harness) { h.Runner.On("node").Fails(fmt.Errorf("%w: node", sys.ErrNotFound)) }, 0, "checked on the box", "exports no"},
		{func(h *clitest.Harness) { h.Runner.On("node").Exits(1) }, 1, "main.ts does not import", ""},
	} {
		h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
		c.node(h)
		reg := cli.NewRegistry()
		Register(reg, nil)
		code := h.Run(reg, "ext", "validate", dir)
		out := h.Out.String() + h.Err.String()
		if code != c.code || !strings.Contains(out, c.want) || (c.notWant != "" && strings.Contains(out, c.notWant)) {
			t.Errorf("exit %d, want %d and %q:\n%s", code, c.code, c.want, out)
		}
	}
}

// The check imports from a folder with its links resolved: Node 26 compares the entry's real path with --allow-fs-read,
// and a Mac's TMPDIR is a link (/var/folders is /private/var/folders).
func TestTheExportsCheckRunsInAResolvedFolder(t *testing.T) {
	dir := entryFolder(t)
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "tmp")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", link)
	h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
	h.Runner.On("node").Responds(marked(`{"exports": {"op": ["hello", "bye"]}}`))
	reg := cli.NewRegistry()
	Register(reg, nil)
	if code := h.Run(reg, "ext", "validate", dir); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.Out.String(), h.Err.String())
	}
	calls := h.Runner.Recorded()
	if len(calls) != 1 {
		t.Fatalf("calls %q", h.Runner.Calls())
	}
	args := calls[0].Cmd.Args
	read := strings.TrimPrefix(args[2], "--allow-fs-read=")
	if !strings.HasPrefix(read, real+string(filepath.Separator)+"abox-exports-") || filepath.Base(read) != "hi" ||
		args[len(args)-1] != read+"/main.ts" {
		t.Errorf("the check reads %q (entry %q), want a folder under %s", read, args[len(args)-1], real)
	}
}

// node26: skips t without a Node 26 on PATH (the gate container has one).
func node26(t *testing.T) {
	t.Helper()
	out, err := exec.Command("node", "-p", "process.versions.node.split('.')[0]").Output()
	if major, _ := strconv.Atoi(strings.TrimSpace(string(out))); err != nil || major < 26 {
		t.Skip("no Node 26 on PATH")
	}
}

// runExports: the check on dir with its links resolved, as checkExports gives it (a Mac's t.TempDir is a link).
func runExports(t *testing.T, dir string) (stdout []byte, mark, stderr string, err error) {
	t.Helper()
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	mark = ext.NewExportsMark()
	cmd := exec.Command("node", ext.ExportsArgs(dir, "main.ts")...)
	cmd.Stdin = strings.NewReader(mark + "\n")
	var e strings.Builder
	cmd.Stderr = &e
	stdout, err = cmd.Output()
	return stdout, mark, e.String(), err
}

// On a real Node 26 the permission model keeps the folder read-only and the network closed; exports come back by kind.
func TestTheExportsScriptOnNode26(t *testing.T) {
	t.Parallel()
	node26(t)
	dir := entryFolder(t)
	main := entryMain + "import { writeFileSync } from 'node:fs';\ntry { writeFileSync(" + strconv.Quote(filepath.Join(dir, "x")) +
		", ''); console.error('WROTE'); } catch {}\nconsole.log('imported');\nexport function backup() {}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.ts"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	got, mark, stderr, err := runExports(t, dir)
	if err != nil || strings.Contains(stderr, "WROTE") || stderr != "imported\n" ||
		strings.TrimSpace(string(got)) != mark+` {"exports":{"op":["hello"],"service":[],"check":[],"backup":["backup"],"restore":[]}}` {
		t.Fatalf("%v: %s", err, got)
	}
}

// An entry that prints a forged answer at import and exits does not pass a manifest naming an op it does not export.
func TestAnEntryCannotForgeItsExports(t *testing.T) {
	t.Parallel()
	node26(t)
	dir := entryFolder(t)
	forged := `{"exports":{"op":["hello","bye"],"service":[],"check":[],"backup":[],"restore":[]}}`
	main := entryMain + "import { writeSync } from 'node:fs';\nwriteSync(1, " + strconv.Quote(forged+"\n") + ");\nprocess.exit(0);\n"
	if err := os.WriteFile(filepath.Join(dir, "main.ts"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	got, mark, _, _ := runExports(t, dir)
	m, err := ext.Parse([]byte(entryExtension), dir)
	if err != nil {
		t.Fatal(err)
	}
	problems, _, err := ext.MissingExports(m, got, mark)
	if err == nil && len(problems) == 0 {
		t.Errorf("forged: %q %v\n%s", problems, err, got)
	}
}

// An entry replacing stdout.write, JSON.stringify and Object.keys still gets its true exports reported.
func TestAnEntryReplacingTheWritersGetsItsTrueExports(t *testing.T) {
	t.Parallel()
	node26(t)
	dir := entryFolder(t)
	main := entryMain + "process.stdout.write = () => true;\nJSON.stringify = () => '{\"exports\":{\"op\":[\"hello\",\"bye\"]}}';\n" +
		"Object.keys = () => ['bye'];\n"
	if err := os.WriteFile(filepath.Join(dir, "main.ts"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	got, mark, stderr, err := runExports(t, dir)
	if err != nil || strings.TrimSpace(string(got)) != mark+` {"exports":{"op":["hello"],"service":[],"check":[],"backup":[],"restore":[]}}` {
		t.Fatalf("%v: %s %s", err, got, stderr)
	}
}

// --allow-fs-read=DIR does not refuse a link in DIR to a file outside (Node 26.13 follows it): the folder rule holds
// only because an extension's folder never holds a link (exttree refuses one, and the box's folder is written from that
// tree).
func TestTheExportCheckReadsTheFolderOnly(t *testing.T) {
	t.Parallel()
	node26(t)
	dir := entryFolder(t)
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "x.ts"), []byte("export const hello = () => 'hi';\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/hostname", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	main := "import { hello } from './sub/x.ts';\nimport { readFileSync } from 'node:fs';\n" +
		"try { readFileSync(" + strconv.Quote(filepath.Join(dir, "link")) + "); console.error('LEAK'); } catch (e) { console.error(e.code); }\n" +
		"export const ops = { hello };\n"
	if err := os.WriteFile(filepath.Join(dir, "main.ts"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	got, mark, stderr, err := runExports(t, dir)
	if err != nil || !strings.HasPrefix(string(got), mark+` {"exports":{"op":["hello"]`) {
		t.Fatalf("%v: %s\n%s", err, stderr, got)
	}
	t.Logf("a link out of the folder, read under the permission model: %s", strings.TrimSpace(stderr))
	if _, err := exttree.FromDir(t.Context(), sys.Session{FS: sys.OSFS{NoSync: true}, Runner: &systest.FakeRunner{}}, dir); err == nil ||
		!strings.Contains(err.Error(), "link is a symbolic link") {
		t.Errorf("a folder with a link: %v", err)
	}
}

// validate strips each page .ts with the local Node; without Node the box checks.
func TestValidateStripsThePagesTypeScript(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "pg")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"extension.json": `{"id": "pg", "version": "1.0.0", "name": "Pg", "description": "A page.", "icon": "icon.png"}`,
		"page.ts": "enum E { A }\n", "icon.png": string(ext.PlaceholderIcon())} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		node func(r *clitest.Harness)
		code int
		want string
	}{
		{func(h *clitest.Harness) {
			h.Runner.On("node").Complains("page.ts:1:1: TypeScript enum is not supported in strip-only mode\n").Exits(1)
		}, 1, "extension pg: the TypeScript of its page cannot be stripped: page.ts:1:1: TypeScript enum"},
		{func(h *clitest.Harness) { h.Runner.On("node").Prints("var x;\n") }, 0, "ok pg 1.0.0"},
		{func(h *clitest.Harness) { h.Runner.On("node").Fails(fmt.Errorf("%w: node", sys.ErrNotFound)) }, 0, "note: the page's TypeScript is checked on the box"},
	} {
		h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
		c.node(h)
		reg := cli.NewRegistry()
		Register(reg, nil)
		code := h.Run(reg, "ext", "validate", dir)
		out := h.Out.String() + h.Err.String()
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("exit %d, want %d and %q:\n%s", code, c.code, c.want, out)
		}
		if calls := h.Runner.Recorded(); len(calls) != 1 || strings.Contains(calls[0].Cmd.Describe(), "--allow-fs-read=") ||
			calls[0].Stdin.Text() != "enum E { A }\n" {
			t.Errorf("node calls: %v", calls)
		}
	}
}
