package hostcall

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

type countingExec struct {
	runs int
	out  string
	err  error
	last sys.Cmd
}

func (e *countingExec) Exec(_ context.Context, _ Call, cmd sys.Cmd) (sys.Result, error) {
	e.runs++
	e.last = cmd
	if e.err != nil {
		return sys.Result{}, e.err
	}
	return sys.Result{Stdout: []byte(e.out)}, nil
}

func testHost(t *testing.T, exec Executor, key string) (*Host, string) {
	t.Helper()
	tree, tmp := t.TempDir(), t.TempDir()
	dir := filepath.Join(tree, "extensions", "stub")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.ts"), []byte("export {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"TMPDIR": tmp}
	return &Host{FS: sys.OSFS{}, Getenv: func(k string) string { return vars[k] }, Exec: exec, Tree: tree, CacheKey: key}, dir
}

func call(req string) Call {
	return Call{Ext: "stub", Export: "render", Request: []byte(req), Key: "k"}
}

func TestADigestHitDoesNotRunAgain(t *testing.T) {
	exec := &countingExec{out: `{"result":{"files":{}}}`}
	h, _ := testHost(t, exec, "")
	for i := 0; i < 3; i++ {
		out, err := h.Call(context.Background(), call(`{"a":1}`))
		if err != nil || string(out) != `{"files":{}}` {
			t.Fatalf("answer %q, %v", out, err)
		}
	}
	if exec.runs != 1 {
		t.Errorf("ran %d times", exec.runs)
	}
	if exec.last.Args[1] != "export" || exec.last.Args[2] != "render" || !exec.last.EmptyEnv {
		t.Errorf("the command: %v", exec.last)
	}
}

func TestADigestMissRunsAgain(t *testing.T) {
	exec := &countingExec{out: `{"result":1}`}
	h, dir := testHost(t, exec, "")
	ctx := context.Background()
	_, _ = h.Call(ctx, call(`{"a":1}`))
	_, _ = h.Call(ctx, call(`{"a":2}`)) // another request
	other := call(`{"a":1}`)
	other.Key = "another binary"
	_, _ = h.Call(ctx, other)
	other = call(`{"a":1}`)
	other.Export = "catalog"
	_, _ = h.Call(ctx, other)
	if exec.runs != 4 {
		t.Errorf("ran %d times, want 4", exec.runs)
	}
	// the extension's folder changed (a new release): a new Host asks again, even from the shared cache
	shared, _ := testHost(t, exec, "77")
	shared.Getenv = h.Getenv
	shared.Tree = h.Tree
	_, _ = shared.Call(ctx, call(`{"a":1}`))
	if err := os.WriteFile(filepath.Join(dir, "main.ts"), []byte("export const x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	again := &Host{FS: shared.FS, Getenv: h.Getenv, Exec: exec, Tree: h.Tree, CacheKey: "77"}
	_, _ = again.Call(ctx, call(`{"a":1}`))
	if exec.runs != 6 {
		t.Errorf("a changed extension was answered from the cache: ran %d times, want 6", exec.runs)
	}
	// the same folder from a second process: the shared cache answers
	third := &Host{FS: shared.FS, Getenv: h.Getenv, Exec: exec, Tree: h.Tree, CacheKey: "77"}
	if out, err := third.Call(ctx, call(`{"a":1}`)); err != nil || string(out) != "1" || exec.runs != 6 {
		t.Errorf("the shared cache did not answer: %q %v, ran %d", out, err, exec.runs)
	}
}

func TestAnErrorIsNotCached(t *testing.T) {
	exec := &countingExec{err: errors.New("boom")}
	h, _ := testHost(t, exec, "88")
	ctx := context.Background()
	if _, err := h.Call(ctx, call(`{}`)); err == nil {
		t.Fatal("a failed run answered")
	}
	exec.err, exec.out = nil, `{"result":null}`
	if _, err := h.Call(ctx, call(`{}`)); !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("a null result: %v", err)
	}
	exec.out = `{"result":"ok"}`
	if out, err := h.Call(ctx, call(`{}`)); err != nil || string(out) != `"ok"` {
		t.Fatalf("after the errors: %q %v", out, err)
	}
	if exec.runs != 3 {
		t.Errorf("ran %d times, want 3: an error was kept", exec.runs)
	}
}

// An answer over AnswerMax is refused, not read whole.
func TestAnOversizedAnswerIsRefused(t *testing.T) {
	exec := &countingExec{out: `{"result":"` + strings.Repeat("x", AnswerMax) + `"}`}
	h, _ := testHost(t, exec, "")
	if _, err := h.Call(context.Background(), call(`{}`)); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("an oversized answer: %v", err)
	}
}

func TestTheCappedWriterStopsAtItsMax(t *testing.T) {
	c := &capped{max: 4}
	if n, err := c.Write([]byte("abcdef")); n != 6 || err != nil || c.buf.String() != "abcd" || !c.over {
		t.Errorf("%d %v %q %v", n, err, c.buf.String(), c.over)
	}
}

// A changed runner asks again (the key holds the runner's modules and Node).
func TestAChangedRunnerAsksAgain(t *testing.T) {
	exec := &countingExec{out: `{"result":1}`}
	h, _ := testHost(t, exec, "")
	before := h.Clone().digest(call(`{}`))
	src := filepath.Join(h.Tree, "runner", "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "extmain.ts"), []byte("// new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if after := h.Clone().digest(call(`{}`)); after == before {
		t.Error("the digest ignores the runner")
	}
}

// A staged release tree has no Node: the call runs the installed tree's.
func TestAStagedTreeRunsTheInstalledTreesNode(t *testing.T) {
	h, _ := testHost(t, &countingExec{}, "")
	h.Getenv = func(string) string { return "" } // not the test build's PATH fallback
	installed := t.TempDir()
	h.P = box.Paths{Tree: installed}
	node := ext.NodeBin(installed)
	if err := os.MkdirAll(filepath.Dir(node), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(node, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := h.Node(); got != node {
		t.Fatalf("Node() = %s, want the installed tree's %s", got, node)
	}
	own := ext.NodeBin(h.Tree)
	if err := os.MkdirAll(filepath.Dir(own), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := h.Node(); got != own {
		t.Fatalf("Node() = %s, want the release tree's own %s", got, own)
	}
}

type stderrExec struct {
	stderr string
	code   int
}

func (e stderrExec) Exec(_ context.Context, _ Call, cmd sys.Cmd) (sys.Result, error) {
	if cmd.Stderr != nil {
		_, _ = cmd.Stderr.Write([]byte(e.stderr))
	}
	return sys.Result{ExitCode: e.code}, nil
}

func TestAFailedExportNamesItsLastStderrLine(t *testing.T) {
	h, _ := testHost(t, stderrExec{stderr: "warming up\nError: Failed to find executable /x/node\n  \n", code: 1}, "")
	_, err := h.Call(context.Background(), call(`{}`))
	if err == nil || err.Error() != "the stub extension's export render exited 1: Error: Failed to find executable /x/node" {
		t.Fatalf("error %v", err)
	}
	dump := "node:internal/modules/cjs/loader:1503\n  throw err;\n  ^\n\nError: Cannot find module '/x/extmain.ts'\n    at Module._load (node:x:1:1) {\n  code: 'MODULE_NOT_FOUND'\n}\n\nNode.js v24.16.0\n"
	h, _ = testHost(t, stderrExec{stderr: dump, code: 1}, "")
	if _, err = h.Call(context.Background(), call(`{}`)); err == nil || !strings.HasSuffix(err.Error(), "exited 1: Error: Cannot find module '/x/extmain.ts'") {
		t.Fatalf("error %v", err)
	}
	long := strings.Repeat("y", 5000)
	h, _ = testHost(t, stderrExec{stderr: strings.Repeat("x", 3000) + "\n" + long, code: 2}, "")
	_, err = h.Call(context.Background(), call(`{}`))
	if err == nil || !strings.HasPrefix(err.Error(), "the stub extension's export render exited 2: y") || len(err.Error()) > 1100 {
		t.Fatalf("error %d bytes: %.80v", len(err.Error()), err)
	}
	h, _ = testHost(t, stderrExec{code: 3}, "")
	if _, err = h.Call(context.Background(), call(`{}`)); err == nil || err.Error() != "the stub extension's export render exited 3" {
		t.Fatalf("error %v", err)
	}
}

// The quoted line is masked like `harness status` and loses the request's option values.
func TestAFailedExportsLineIsMasked(t *testing.T) {
	req := `{"plugin_configs":[{"ext":"x","options":{"api_token":"hunter2-plain-value","nested":{"pw":"swordfish99"}}}]}`
	for _, stderr := range []string{
		"Error: bad plugin config hunter2-plain-value and swordfish99\n",
		"Error: bad key " + fakeKey + "\n",
		"logged: Bearer abcdef\n",
	} {
		h, _ := testHost(t, stderrExec{stderr: stderr, code: 1}, "")
		_, err := h.Call(context.Background(), call(req))
		if err == nil {
			t.Fatal("no error")
		}
		for _, secret := range []string{"hunter2-plain-value", "swordfish99", fakeKey, "abcdef"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("%q leaks %q: %v", stderr, secret, err)
			}
		}
		if !strings.Contains(err.Error(), "[MASKED]") {
			t.Fatalf("no mask: %v", err)
		}
	}
}

// fakeKey looks like a provider key without being one in the tree (the secrets guard).
var fakeKey = "sk-" + "abcdefghijklmnop1234"
