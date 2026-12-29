package ops

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// lsRemote answers git ls-remote --tags with tags (or fails as an unreachable host), counting the calls.
func (w *credWorld) lsRemote(fail bool, tags ...string) *int {
	calls := new(int)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" && slices.Contains(c.Args, "ls-remote") }).Responds(func(c sys.Cmd) sys.Result {
		*calls++
		if fail {
			return sys.Result{ExitCode: 128, Stderr: []byte("fatal: unable to access 'https://example.com/acme/outside-hello/': Could not resolve host: example.com\n")}
		}
		if !slices.Contains(c.Args, "--tags") || c.Args[len(c.Args)-1] != "https://example.com/acme/outside-hello" {
			return sys.Result{ExitCode: 2, Stderr: []byte("fatal: unexpected " + strings.Join(c.Args, " "))}
		}
		var out string
		for _, t := range tags {
			out += strings.Repeat("ab", 20) + "\trefs/tags/" + t + "\n" + strings.Repeat("cd", 20) + "\trefs/tags/" + t + "^{}\n"
		}
		return sys.Result{Stdout: []byte(out)}
	})
	return calls
}

func TestAnUpdateOnAVersionTagMovesToTheNewestTag(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.addHello("git", "v1.0.0")
	clones := w.gitServes(strings.Repeat("cd", 20))
	calls := w.lsRemote(false, "v1.0.0", "v1.5.0", "v2.0.0", "v3.0.0-rc.1", "main-snapshot")

	p := w.updatePlan(`{"id":"` + helloID + `"}`)
	if c := p.Consent; c == nil || !c.OK || p.Tag != "v2.0.0" || p.Newest != "" {
		t.Fatalf("the plan: %+v", p)
	}
	if *calls != 1 || len(*clones) != 1 || !strings.Contains((*clones)[0], "--branch v2.0.0 -- https://example.com/acme/outside-hello ") {
		t.Errorf("ls-remote %d, clones %q", *calls, *clones)
	}
	// --ref still wins: the tags are not read
	if p := w.updatePlan(`{"id":"` + helloID + `","ref":"v1.5.0"}`); p.Consent == nil || p.Tag != "" || *calls != 1 ||
		!strings.Contains((*clones)[1], "--branch v1.5.0 -- ") {
		t.Errorf("--ref: %+v, ls-remote %d, clones %q", p, *calls, *clones)
	}
}

func TestAnUpdateAtTheNewestTagHasNothingToDo(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.addHello("git", "v1.0.0")
	clones := w.gitServes(strings.Repeat("cd", 20))
	w.lsRemote(false, "v0.9.0", "v1.0.0", "v1.1.0-rc.1")
	if p := w.updatePlan(`{"id":"` + helloID + `"}`); p.Newest != "v1.0.0" || p.Consent != nil || len(*clones) != 0 {
		t.Fatalf("the plan: %+v, clones %q", p, *clones)
	}
}

func TestABranchIsFetchedAgainWithoutReadingTags(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.addHello("git", "main")
	clones := w.gitServes(strings.Repeat("cd", 20))
	calls := w.lsRemote(false, "v9.0.0")
	if p := w.updatePlan(`{"id":"` + helloID + `"}`); p.Consent == nil || p.Tag != "" || *calls != 0 ||
		!strings.Contains((*clones)[0], "--branch main -- ") {
		t.Fatalf("the plan: %+v, ls-remote %d, clones %q", p, *calls, *clones)
	}
}

func TestAnUnreachableRemoteFailsTheUpdateNamingIt(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.addHello("git", "v1.0.0")
	clones := w.gitServes(strings.Repeat("cd", 20))
	w.lsRemote(true)
	a, line := w.ask("ext.update", `{"id":"`+helloID+`","step":"plan"}`)
	if a.OK || !strings.Contains(line, "could not fetch https://example.com/acme/outside-hello") || len(*clones) != 0 {
		t.Fatalf("%s (clones %q)", line, *clones)
	}
}

func TestTheCheckRecordsTheNewestTagAndTheListShowsIt(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.addHello("git", "v1.0.0")
	clones := w.gitServes(strings.Repeat("cd", 20))
	w.lsRemote(false, "v1.0.0", "v1.3.0")
	a, line := w.ask("ext.update", `{"step":"check"}`)
	if !a.OK {
		t.Fatal(line)
	}
	got := a.Result.(*ExtUpdateCheck).Extensions
	if len(got) != 1 || got[0].ID != helloID || got[0].Latest != "v1.3.0" || got[0].Newer != "1.3.0" || got[0].Tag != "v1.0.0" || len(*clones) != 0 {
		t.Fatalf("the check: %+v, clones %q", got, *clones)
	}
	if l := got[0].Line(); l != "outside-hello 1.0.0: 1.3.0 available, run sudo abox ext update outside-hello" {
		t.Errorf("the line: %q", l)
	}
	data, err := os.ReadFile(filepath.Join(box.OutsideCatalog(w.d.P), helloID, ext.SourceFile))
	if src, perr := ext.ParseSource(data); err != nil || perr != nil || src.Latest != "v1.3.0" || src.CheckedAt == "" || src.Ref != "v1.0.0" {
		t.Errorf("the source: %s %v %v", data, err, perr)
	}
	if got := ext.DigestFiles(treeFiles(t, w.helloTree())); got != ext.DigestFiles(treeFiles(t, fixtureDir(t, helloID))) {
		t.Error("the check changed the tree")
	}
	a, line = w.ask("ext.list", `{}`)
	if !a.OK {
		t.Fatal(line)
	}
	for _, x := range a.Result.(*ExtList).Extensions {
		if x.ID == helloID && (x.Latest != "1.3.0" || x.StateWord() != "installed, 1.3.0 available") {
			t.Errorf("the list: %q %q", x.Latest, x.StateWord())
		}
	}
	// named: the same; a branch has no tag to look for
	if a, line := w.ask("ext.update", `{"id":"`+helloID+`","step":"check"}`); !a.OK || len(a.Result.(*ExtUpdateCheck).Extensions) != 1 {
		t.Errorf("check ID: %s", line)
	}
}

func TestTheCheckSkipsABranchAndNamesAnUnreachableRemote(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.addHello("git", "main")
	if a, line := w.ask("ext.update", `{"step":"check"}`); !a.OK || len(a.Result.(*ExtUpdateCheck).Extensions) != 0 {
		t.Errorf("a branch: %s", line)
	}
	if a, line := w.ask("ext.update", `{"id":"`+helloID+`","step":"check"}`); a.OK || !strings.Contains(line, "is not on a version tag") {
		t.Errorf("check ID on a branch: %s", line)
	}
	w = newValuesWorld(t)
	w.addHello("git", "v1.0.0")
	w.lsRemote(true)
	a, line := w.ask("ext.update", `{"step":"check"}`)
	if got := a.Result.(*ExtUpdateCheck).Extensions; !a.OK || len(got) != 1 || !strings.Contains(got[0].Problem, "could not fetch https://example.com/acme/outside-hello") {
		t.Errorf("unreachable: %s", line)
	}
}

// The check writes the source record under the apply lock an update's swap holds, and reads it again there: an update
// that replaced the record meanwhile keeps it (its digest), and the check adds only latest.
func TestTheCheckWritesTheRecordUnderTheApplyLock(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.addHello("git", "v1.0.0")
	w.lsRemote(false, "v1.0.0", "v1.3.0")
	held, err := sys.AcquireApplyLock(context.Background(), w.d.P.Etc, func(string) string { return "" }, 0)
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		c   *ExtUpdateCheck
		err error
	}
	done := make(chan result, 1)
	go func() {
		c, err := extCheck(context.Background(), w.d, ExtUpdateArgs{Step: StepCheck})
		done <- result{c, err}
	}()
	select {
	case r := <-done:
		held.Release()
		t.Fatalf("the check wrote while an update held the apply lock: %+v %v", r.c, r.err)
	case <-time.After(300 * time.Millisecond):
	}
	// the update swaps the tree in while it holds the lock: a new record
	file := filepath.Join(box.OutsideCatalog(w.d.P), helloID, ext.SourceFile)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	src, err := ext.ParseSource(data)
	if err != nil {
		t.Fatal(err)
	}
	src.Digest, src.Commit = "sha256:"+strings.Repeat("e", 64), strings.Repeat("ef", 20)
	if err := os.WriteFile(file, mustMarshal(t, src), 0o600); err != nil {
		t.Fatal(err)
	}
	held.Release()
	r := <-done
	if r.err != nil || len(r.c.Extensions) != 1 || r.c.Extensions[0].Latest != "v1.3.0" {
		t.Fatalf("the check: %+v %v", r.c, r.err)
	}
	data, err = os.ReadFile(file)
	got, perr := ext.ParseSource(data)
	if err != nil || perr != nil || got.Digest != src.Digest || got.Commit != src.Commit || got.Latest != "v1.3.0" {
		t.Errorf("the record after the check: %s %v %v", data, err, perr)
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
