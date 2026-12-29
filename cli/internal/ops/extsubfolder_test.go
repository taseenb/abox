package ops

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// gitServesIn: outside-hello in the folder sub only, and a link out of the clone to the same extension.
func (w *credWorld) gitServesIn(commit, sub string) *[]string {
	clones := &[]string{}
	v2, outside := fixtureDir(w.t, "outside-hello-v2"), w.t.TempDir()
	if err := os.CopyFS(filepath.Join(outside, "hello"), os.DirFS(v2)); err != nil {
		w.t.Fatal(err)
	}
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" && slices.Contains(c.Args, "clone") }).Responds(func(c sys.Cmd) sys.Result {
		*clones = append(*clones, strings.Join(c.Args, " "))
		work := c.Args[len(c.Args)-1]
		err := os.CopyFS(filepath.Join(work, sub), os.DirFS(v2))
		if err == nil {
			err = os.WriteFile(filepath.Join(work, "README.md"), []byte("examples\n"), 0o644)
		}
		if err == nil {
			err = os.Symlink(filepath.Join(outside, "hello"), filepath.Join(work, "out"))
		}
		if err != nil {
			return sys.Result{ExitCode: 128, Stderr: []byte("fatal: " + err.Error())}
		}
		return sys.Result{}
	})
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" && slices.Contains(c.Args, "rev-parse") }).Prints(commit + "\n")
	return clones
}

func TestAnExtensionIsAddedFromARepositorysFolderAndUpdatedFromIt(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := (&fakeApply{}).on(w)
	clones := w.gitServesIn(strings.Repeat("cd", 20), "examples/hello")

	p := w.stagePlan(`{"url":"` + helloURL + `@main","path":"examples/hello"}`)
	c := p.Consent
	if c == nil || !c.OK || c.ID != helloID || c.Source == nil || c.Source.Path != "examples/hello" {
		t.Fatalf("the plan: %+v %+v", p, c)
	}
	if src := w.stagedSource(c.Staged); src.Path != "examples/hello" {
		t.Errorf("the staged source.json: %+v", src)
	}
	if a, line := w.ask("ext.stage", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`"}`); !a.OK || len(f.sources) != 1 {
		t.Fatalf("apply: %s", line)
	}
	data, err := os.ReadFile(filepath.Join(box.OutsideCatalog(w.d.P), helloID, ext.SourceFile))
	if err != nil {
		t.Fatal(err)
	}
	if src, err := ext.ParseSource(data); err != nil || src.Path != "examples/hello" {
		t.Fatalf("the installed source.json: %+v %v", src, err)
	}
	if string(treeFiles(t, w.helloTree())["README.md"]) == "examples\n" {
		t.Error("the repository's root went into the tree")
	}
	// the update fetches the repository again and reads the recorded folder
	u := w.updatePlan(`{"id":"` + helloID + `","ref":"v3"}`)
	if u.Consent == nil || !u.Consent.OK || u.Consent.Source.Path != "examples/hello" {
		t.Fatalf("the update's plan: %+v", u.Consent)
	}
	if len(*clones) != 2 {
		t.Errorf("clones: %q", *clones)
	}
}

func TestAFolderOutsideTheRepositoryIsRefused(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.gitServesIn(strings.Repeat("cd", 20), "examples/hello")
	for _, c := range []struct{ path, want string }{
		{"../hello", "`..`"},
		{"examples/../../x", "`..`"},
		{"/etc", "absolute"},
	} {
		a, line := w.ask("ext.stage", `{"url":"`+helloURL+`","path":"`+c.path+`","step":"plan"}`)
		if a.OK || !strings.Contains(line, c.want) {
			t.Errorf("--path %s: want %q, got %s", c.path, c.want, line)
		}
	}
	p := w.stagePlan(`{"url":"` + helloURL + `","path":"out"}`)
	if p.Consent == nil || p.Consent.OK || !strings.Contains(strings.Join(p.Consent.Problems, " "), "symbolic link") {
		t.Errorf("a link out: %+v", p.Consent)
	}
	if a, line := w.ask("ext.stage", `{"id":"`+helloID+`","step":"apply","path":"x","digest":"sha256:`+strings.Repeat("a", 64)+`"}`); a.OK || !strings.Contains(line, "step plan only") {
		t.Errorf("a path on the apply: %s", line)
	}
}
