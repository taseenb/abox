package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The box's steps and git are fakes.

const helloID = "outside-hello"

func fixtureDir(t *testing.T, name string) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "outside", name))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func treeFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = data
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func (w *credWorld) helloTree() string {
	return filepath.Join(box.OutsideCatalog(w.d.P), helloID, ext.OutsideTree)
}

func (w *credWorld) addHello(kind, ref string) *fakeApply {
	w.t.Helper()
	cat := box.OutsideCatalog(w.d.P)
	if err := os.MkdirAll(filepath.Join(cat, helloID), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.CopyFS(w.helloTree(), os.DirFS(fixtureDir(w.t, helloID))); err != nil {
		w.t.Fatal(err)
	}
	location := "https://example.com/acme/outside-hello"
	if kind != "git" {
		location = "outside-hello"
	}
	digest := ext.DigestFiles(treeFiles(w.t, w.helloTree()))
	src := fmt.Sprintf(`{"v": 1, "kind": %q, "location": %q, "ref": %q, "digest": %q, "files": 4, "bytes": 1,
  "added_at": "2026-11-10T00:00:00Z", "added_by": "tester", "via": "cli"}`, kind, location, ref, digest)
	if err := os.WriteFile(filepath.Join(cat, helloID, ext.SourceFile), []byte(src), 0o600); err != nil {
		w.t.Fatal(err)
	}
	f := (&fakeApply{}).on(w)
	w.planThenApply("ext.add", `{"id":"`+helloID+`"}`)
	resolved, _ := ext.Resolve(nil, nil, helloID)
	w.installed(`"` + helloID + `":{"v":3,"origin":"outside","version":"1.0.0","options_hash":"` + ext.Hash(resolved) +
		`","status":"installed","digest":"` + digest + `","journal":[{"n":1,"kind":"unit","key":"abox-outside-hello.service","undo":"remove","gen":1}]}`)
	f.sources = nil
	return f
}

func (w *credWorld) gitServes(commit string) *[]string {
	clones := &[]string{}
	v2 := fixtureDir(w.t, "outside-hello-v2")
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" && slices.Contains(c.Args, "clone") }).Responds(func(c sys.Cmd) sys.Result {
		*clones = append(*clones, strings.Join(c.Args, " "))
		if err := os.CopyFS(c.Args[len(c.Args)-1], os.DirFS(v2)); err != nil {
			return sys.Result{ExitCode: 128, Stderr: []byte("fatal: " + err.Error())}
		}
		return sys.Result{}
	})
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" && slices.Contains(c.Args, "rev-parse") }).Prints(commit + "\n")
	return clones
}

func (w *credWorld) updatePlan(args string) *ExtUpdatePlan {
	w.t.Helper()
	a, line := w.ask("ext.update", strings.TrimSuffix(args, "}")+`,"step":"plan"}`)
	if !a.OK {
		w.t.Fatalf("ext.update plan: %s", line)
	}
	return a.Result.(*ExtUpdatePlan)
}

func TestAnOutsideExtensionIsUpdatedFromItsGitRepository(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := w.addHello("git", "main")
	before := ext.DigestFiles(treeFiles(t, w.helloTree()))
	clones := w.gitServes(strings.Repeat("cd", 20))

	p := w.updatePlan(`{"id":"` + helloID + `"}`)
	c := p.Consent
	if c == nil || !c.OK || c.Version != "2.0.0" || c.Diff == nil || c.Plan == nil || !c.Plan.Valid {
		t.Fatalf("the plan: %+v", p)
	}
	if !strings.HasPrefix(p.Digest, c.Digest+":") || len(p.Digest) != len(c.Digest)+65 {
		t.Errorf("the digest %q, the staged tree's %q", p.Digest, c.Digest)
	}
	if len(*clones) != 1 || !strings.Contains((*clones)[0], "--branch main -- https://example.com/acme/outside-hello ") {
		t.Errorf("clones: %q", *clones)
	}
	if got := ext.DigestFiles(treeFiles(t, w.helloTree())); got != before || len(f.sources) != 0 {
		t.Fatalf("the plan changed the installed tree, or applied")
	}

	a, line := w.ask("ext.update", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`"}`)
	if !a.OK || !a.Result.(*ConfigApplied).Applied || len(f.sources) != 1 {
		t.Fatalf("apply: %s", line)
	}
	if got := ext.DigestFiles(treeFiles(t, w.helloTree())); got != c.Digest {
		t.Errorf("the catalog's tree is %s, the staged one was %s", got, c.Digest)
	}
	// source.json records the face that put it there (the web, not the CLI's add)
	data, err := os.ReadFile(filepath.Join(box.OutsideCatalog(w.d.P), helloID, ext.SourceFile))
	if err != nil {
		t.Fatal(err)
	}
	if src, err := ext.ParseSource(data); err != nil || src.Via != "web" || src.Digest != c.Digest {
		t.Errorf("the updated source.json: %+v %v", src, err)
	}
	// the tree it replaced is kept as the previous one, nothing else
	staged, _ := os.ReadDir(filepath.Join(box.OutsideCatalog(w.d.P), ext.StagedDir))
	if len(staged) != 1 || staged[0].Name() != ext.PrevDir {
		t.Errorf("left in .staged: %v", staged)
	}
	lines := auditLines(t, w.d)
	last := lines[len(lines)-1]
	if last["op"] != "ext.update" || allArgs(last["args"].(map[string]any)) != "id="+helloID+" step=apply" {
		t.Errorf("audit: %v", last)
	}

	w.updatePlan(`{"id":"` + helloID + `","ref":"v3.0.0"}`)
	if len(*clones) != 2 || !strings.Contains((*clones)[1], "--branch v3.0.0 -- ") {
		t.Errorf("clones: %q", *clones)
	}
}

func TestAnUpdateAppliesToAHandFormattedFile(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := w.addHello("git", "main")
	w.gitServes(strings.Repeat("cd", 20))
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(w.adminText())); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.adminFile(), compact.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	p := w.updatePlan(`{"id":"` + helloID + `"}`)
	if p.Consent == nil || !p.Consent.OK || p.Digest == "" {
		t.Fatalf("the plan: %+v", p)
	}
	a, line := w.ask("ext.update", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`"}`)
	if !a.OK || !a.Result.(*ConfigApplied).Applied || len(f.sources) != 1 {
		t.Fatalf("apply: %s", line)
	}
}

func TestAnUpdatesApplyIsOnlyItsPlan(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := w.addHello("git", "main")
	before := ext.DigestFiles(treeFiles(t, w.helloTree()))
	w.gitServes(strings.Repeat("cd", 20))
	p := w.updatePlan(`{"id":"` + helloID + `"}`)
	staged := strings.TrimPrefix(p.Consent.Digest, "sha256:")

	for _, c := range []struct{ name, digest string }{
		{"no digest", ""},
		{"not a digest", "sha256:abc"},
		{"another tree", "sha256:" + strings.Repeat("0", 64) + p.Digest[len(p.Consent.Digest):]},
		{"another plan", p.Consent.Digest + ":" + strings.Repeat("0", 64)},
	} {
		a, line := w.ask("ext.update", `{"id":"`+helloID+`","step":"apply","digest":"`+c.digest+`"}`)
		if a.OK || (a.Error.Kind != KindConflict && a.Error.Kind != KindBadRequest) || len(f.sources) != 0 {
			t.Errorf("%s: %s", c.name, line)
		}
		if got := ext.DigestFiles(treeFiles(t, w.helloTree())); got != before {
			t.Errorf("%s: the installed tree changed", c.name)
		}
		if _, err := os.Stat(filepath.Join(box.OutsideCatalog(w.d.P), ext.StagedDir, staged)); err != nil {
			t.Errorf("%s: the staged tree is gone: %v", c.name, err)
		}
	}

	w.planThenApply("ext.add", `{"id":"mise"}`)
	f.sources = nil
	a, line := w.ask("ext.update", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`"}`)
	if a.OK || a.Error.Kind != KindConflict || len(f.sources) != 0 || ext.DigestFiles(treeFiles(t, w.helloTree())) != before {
		t.Errorf("a changed configuration: %s", line)
	}
	p = w.updatePlan(`{"id":"` + helloID + `"}`)
	if a, line := w.ask("ext.update", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`"}`); !a.OK {
		t.Errorf("planned again: %s", line)
	}
}

// The web cannot update a folder's or a zip's extension: it was on the admin's machine.
func TestUpdateRefusalsFromTheWeb(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.addHello("dir", "")
	for _, c := range []struct {
		name, args string
		kind       Kind
		says       string
	}{
		{"a folder's", `{"id":"` + helloID + `","step":"plan"}`, KindRefused, "did not come from a git repository"},
		{"abox's own", `{"id":"docker","step":"plan"}`, KindBadRequest, "abox's own extension"},
		{"unknown", `{"id":"nope","step":"plan"}`, KindBadRequest, ""},
		{"a ref with a dash", `{"id":"` + helloID + `","ref":"-x","step":"plan"}`, KindBadRequest, "ref:"},
		{"a URL as its ref", `{"id":"` + helloID + `","ref":"https://evil.example/x","step":"plan"}`, KindBadRequest, "ref:"},
		{"a source", `{"id":"` + helloID + `","from":"https://evil.example/x","step":"plan"}`, KindBadRequest, ""},
		// the CLI's other fields are in process only too: the web sets no option and applies nothing unplanned
		{"options set", `{"id":"` + helloID + `","set":["a=b"],"step":"plan"}`, KindBadRequest, ""},
		{"an unplanned apply", `{"id":"` + helloID + `","step":"apply","digest":"sha256:` + strings.Repeat("a", 64) + `","unplanned":true}`, KindBadRequest, ""},
		{"no step", `{"id":"` + helloID + `"}`, KindRefused, ""},
	} {
		a, line := w.ask("ext.update", c.args)
		if a.OK || (c.name != "no step" && a.Error.Kind != c.kind) || !strings.Contains(line, c.says) {
			t.Errorf("%s: %s", c.name, line)
		}
	}
	for _, call := range w.h.Runner.Recorded() {
		if call.Cmd.Name == "git" {
			t.Errorf("git ran: %q", call.Cmd.Args)
		}
	}
}

func TestAPinnedGitSourceHasNothingToUpdate(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	pin := strings.Repeat("ef", 20)
	w.addHello("git", pin)
	clones := w.gitServes(strings.Repeat("cd", 20))
	if p := w.updatePlan(`{"id":"` + helloID + `"}`); p.Pinned != pin || p.Consent != nil || p.Digest != "" || len(*clones) != 0 {
		t.Errorf("pinned: %+v %q", p, *clones)
	}
}

// The diff is against the changed tree.
func TestAnUpdateFromTheWebRepairsATreeChangedSinceItWasApproved(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := w.addHello("git", "main")
	if err := os.WriteFile(filepath.Join(w.helloTree(), "README.md"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed := ext.DigestFiles(treeFiles(t, w.helloTree()))
	w.gitServes(strings.Repeat("cd", 20))
	p := w.updatePlan(`{"id":"` + helloID + `"}`)
	c := p.Consent
	if c == nil || !c.OK || c.Diff == nil || c.Diff.FromVersion != "1.0.0" || c.Diff.FromDigest != changed || p.Digest == "" {
		t.Fatalf("the plan: %+v %+v", p, c)
	}
	a, line := w.ask("ext.update", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`"}`)
	if !a.OK || !a.Result.(*ConfigApplied).Applied || len(f.sources) != 1 {
		t.Fatalf("apply: %s", line)
	}
	if got := ext.DigestFiles(treeFiles(t, w.helloTree())); got != c.Digest {
		t.Errorf("the catalog's tree is %s, the staged one was %s", got, c.Digest)
	}
}

func TestRemoveDeletesAnOutsideExtensionsTree(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.addHello("git", "main")
	// the box's steps remove the record, as the engine does
	w.d.Apply = func(_ context.Context, b *apply.Box, _ string) error {
		b.Started = true
		w.installed("")
		return nil
	}
	p, res := w.planThenApply("ext.remove", `{"id":"`+helloID+`"}`)
	dir := filepath.Join(box.OutsideCatalog(w.d.P), helloID)
	if !slices.Equal(p.Deletes, []string{dir}) || !res.Applied || !slices.Equal(res.Deleted, []string{dir}) {
		t.Errorf("remove: %+v %+v", p, res)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Errorf("%s is still there", dir)
	}
}

// keepHello leaves outside-hello's tree in the catalog with nothing holding it.
func (w *credWorld) keepHello() {
	w.t.Helper()
	w.addHello("git", "main")
	w.planThenApply("ext.remove", `{"id":"`+helloID+`"}`) // the fake apply keeps the record: the tree stays
	w.installed("")
	if _, err := os.Stat(w.helloTree()); err != nil || strings.Contains(w.extensions(), helloID) {
		w.t.Fatalf("not kept: %v %s", err, w.extensions())
	}
}

// A kept tree is one a hand edit dropped from the admin's file, or one that no longer loads.
func TestRemoveDeletesAKeptTree(t *testing.T) {
	t.Parallel()
	for _, broken := range []bool{false, true} {
		t.Run(fmt.Sprintf("broken=%v", broken), func(t *testing.T) {
			w := newValuesWorld(t)
			w.keepHello()
			if broken { // changed since it was approved
				if err := os.WriteFile(filepath.Join(w.helloTree(), "README.md"), []byte("changed\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if x := w.entry(helloID); x.Status != "broken" || x.Problem == "" {
					t.Fatalf("not broken: %+v", x)
				}
			}
			exts := w.extensions()
			dir := filepath.Join(box.OutsideCatalog(w.d.P), helloID)
			p, res := w.planThenApply("ext.remove", `{"id":"`+helloID+`"}`)
			if !slices.Equal(p.Deletes, []string{dir}) || !res.Applied || !slices.Equal(res.Deleted, []string{dir}) {
				t.Errorf("remove: %+v %+v", p, res)
			}
			if _, err := os.Stat(dir); err == nil {
				t.Errorf("%s is still there", dir)
			}
			if got := w.extensions(); got != exts {
				t.Errorf("the admin's extensions changed: %s, were %s", got, exts)
			}
			if a, line := w.ask("ext.remove", `{"id":"`+helloID+`","step":"plan"}`); a.OK {
				t.Errorf("removed twice: %s", line)
			}
		})
	}
}

// Adding again an extension whose tree was kept shows its consent again, read-only.
func TestAKeptTreeIsAddedAgainAfterItsConsent(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.keepHello()
	p := w.plan("ext.add", `{"id":"`+helloID+`","step":"plan"}`)
	c := p.Consent
	if c == nil || !c.OK || c.ID != helloID || c.Version != "1.0.0" || c.Staged != "" || c.Source == nil ||
		c.Source.Kind != "git" || c.Source.Ref != "main" || len(c.Others) == 0 || c.Diff != nil {
		t.Fatalf("the consent: %+v", c)
	}
	if want := ext.DigestFiles(treeFiles(t, w.helloTree())); c.Digest != want {
		t.Errorf("the consent's digest %s, the tree's %s", c.Digest, want)
	}
	a, line := w.ask("ext.add", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`"}`)
	if !a.OK || !a.Result.(*ConfigApplied).Applied || !strings.Contains(w.extensions(), helloID) {
		t.Fatalf("apply: %s", line)
	}
	for _, id := range []string{helloID, "mise"} {
		if p := w.plan("ext.add", `{"id":"`+id+`","step":"plan"}`); p.Consent != nil {
			t.Errorf("%s: a consent: %+v", id, p.Consent)
		}
	}
}
