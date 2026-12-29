package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func stripsWithNode(w *extWorld) {
	w.t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		w.t.Skip("no node on PATH")
	}
	w.run.On(ext.NodeBin(w.p.Tree)).Responds(func(c sys.Cmd) sys.Result {
		cmd := exec.CommandContext(context.Background(), node, c.Args...)
		cmd.Stdin = c.Stdin
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		code := 0
		if err != nil {
			code = 1
		}
		return sys.Result{ExitCode: code, Stdout: out, Stderr: []byte(stderr.String())}
	})
}

// A page's .ts is placed as JavaScript under its own name; non-erasable TypeScript fails the apply with file, line and
// column, placing nothing. A one-script page.ts becomes page.js beside abox's index.html.
func TestAPagesTypeScriptIsStrippedWhenPlaced(t *testing.T) {
	w := newExtWorld(t)
	stripsWithNode(w)
	hello := filepath.Join(w.catalog, "hello")
	if err := sys.CopyTree(filepath.Join(w.catalog, "pages", "hello"), hello); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(hello, "web", "view.ts"), "export const n: number = 1;\n\nenum E { A }\n", 0o644)
	if err := w.e.Load(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	d := w.desired(`{"extensions": {"hello": {}}}`)
	err := w.e.Apply(d)
	if err == nil || reason(err) != "extension hello: its page cannot be stripped, so nothing was placed: web/view.ts:3:1: TypeScript enum is not supported in strip-only mode" {
		t.Fatalf("apply: %v", err)
	}
	dir := filepath.Join(w.p.Etc, "pages", "hello")
	if _, err := os.Lstat(filepath.Join(dir, "index.html")); !os.IsNotExist(err) {
		t.Errorf("index.html was placed: %v", err)
	}

	writeTestFile(t, filepath.Join(hello, "web", "view.ts"), "export const n: number = 1;\n", 0o644)
	if err := w.e.Load(); err != nil {
		t.Fatal(err)
	}
	w.mustApply(d)
	if got := w.read(filepath.Join(dir, "view.ts")); got != "export const n         = 1;\n" {
		t.Errorf("view.ts placed: %q", got)
	}

	if err := os.RemoveAll(filepath.Join(hello, "web")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(hello, "page.ts"), "const el: HTMLElement | null = document.getElementById(\"page\");\n", 0o644)
	if err := w.e.Load(); err != nil {
		t.Fatal(err)
	}
	w.mustApply(d)
	if got := w.read(filepath.Join(dir, "page.js")); got != "const el                     = document.getElementById(\"page\");\n" {
		t.Errorf("page.js placed: %q", got)
	}
	if got := w.read(filepath.Join(dir, "index.html")); got != string(w.e.Cat["hello"].PageShell()) {
		t.Errorf("index.html placed: %q", got)
	}
	for _, gone := range []string{"view.ts", "app.js", "page.ts"} {
		if _, err := os.Lstat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Errorf("%s: %v", gone, err)
		}
	}
}

// The stripper gets the bytes on stdin and reads no file: no --allow-fs-read, no path.
func TestThePageStripperReadsNoFile(t *testing.T) {
	w := newExtWorld(t)
	hello := filepath.Join(w.catalog, "hello")
	if err := sys.CopyTree(filepath.Join(w.catalog, "pages", "hello"), hello); err != nil {
		t.Fatal(err)
	}
	const view = "export const n: number = 1;\n"
	writeTestFile(t, filepath.Join(hello, "web", "view.ts"), view, 0o644)
	if err := w.e.Load(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	w.run.On(ext.NodeBin(w.p.Tree)).Prints("export const n         = 1;\n")
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	var strips int
	for _, c := range w.run.Recorded() {
		if c.Cmd.Name != ext.NodeBin(w.p.Tree) {
			continue
		}
		strips++
		if args := strings.Join(c.Cmd.Args, " "); strings.Contains(args, "--allow-fs-read") || strings.Contains(args, hello) ||
			c.Stdin.Text() != view {
			t.Errorf("strip: %q, stdin %q", c.Cmd.Args, c.Stdin.Text())
		}
	}
	if strips != 1 {
		t.Errorf("%d strips", strips)
	}
}
