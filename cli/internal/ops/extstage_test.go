package ops

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// git is a fake (gitServes: outside-hello 2.0.0).

const helloURL = "https://example.com/acme/outside-hello"

func (w *credWorld) stagePlan(args string) *ExtStagePlan {
	w.t.Helper()
	a, line := w.ask("ext.stage", strings.TrimSuffix(args, "}")+`,"step":"plan"}`)
	if !a.OK {
		w.t.Fatalf("ext.stage plan: %s", line)
	}
	return a.Result.(*ExtStagePlan)
}

func (w *credWorld) stagedSource(hex string) *ext.Source {
	w.t.Helper()
	data, err := os.ReadFile(filepath.Join(box.OutsideCatalog(w.d.P), ext.StagedDir, hex, ext.SourceFile))
	if err != nil {
		w.t.Fatal(err)
	}
	src, err := ext.ParseSource(data)
	if err != nil {
		w.t.Fatal(err)
	}
	return src
}

func TestAnOutsideExtensionIsAddedFromAGitURL(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := (&fakeApply{}).on(w)
	commit := strings.Repeat("cd", 20)
	clones := w.gitServes(commit)
	before := w.adminText()

	p := w.stagePlan(`{"url":"` + helloURL + `@v2.0.0"}`)
	c := p.Consent
	if c == nil || !c.OK || c.ID != helloID || c.Version != "2.0.0" || c.Staged == "" || c.Plan == nil || !c.Plan.Valid {
		t.Fatalf("the plan: %+v %+v", p, c)
	}
	if c.Source == nil || c.Source.Kind != "git" || c.Source.Location != helloURL || c.Source.Ref != "v2.0.0" || c.Source.Commit != commit {
		t.Errorf("the source: %+v", c.Source)
	}
	if !strings.HasPrefix(p.Digest, c.Digest+":") || len(p.Digest) != len(c.Digest)+65 {
		t.Errorf("the digest %q, the staged tree's %q", p.Digest, c.Digest)
	}
	if len(*clones) != 1 || !strings.Contains((*clones)[0], "--branch v2.0.0 -- "+helloURL+" ") {
		t.Errorf("clones: %q", *clones)
	}
	if src := w.stagedSource(c.Staged); src.Via != "web" || src.Commit != commit {
		t.Errorf("the staged source.json: %+v", src)
	}
	if w.adminText() != before || len(f.sources) != 0 {
		t.Fatal("the plan changed the admin's file, or applied")
	}
	if _, err := os.Stat(filepath.Join(box.OutsideCatalog(w.d.P), helloID)); !os.IsNotExist(err) {
		t.Fatalf("the plan installed the tree: %v", err)
	}

	a, line := w.ask("ext.stage", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`"}`)
	if !a.OK || !a.Result.(*ConfigApplied).Applied || len(f.sources) != 1 {
		t.Fatalf("apply: %s", line)
	}
	if got := ext.DigestFiles(treeFiles(t, w.helloTree())); got != c.Digest {
		t.Errorf("the catalog's tree is %s, the staged one was %s", got, c.Digest)
	}
	data, err := os.ReadFile(filepath.Join(box.OutsideCatalog(w.d.P), helloID, ext.SourceFile))
	if err != nil {
		t.Fatal(err)
	}
	if src, err := ext.ParseSource(data); err != nil || src.Via != "web" || src.Kind != "git" || src.Location != helloURL ||
		src.Ref != "v2.0.0" || src.Commit != commit || src.Digest != c.Digest {
		t.Errorf("the installed source.json: %+v %v", src, err)
	}
	if !strings.Contains(w.adminText(), `"`+helloID+`": {}`) {
		t.Errorf("the admin's file: %s", w.adminText())
	}
	if staged, _ := os.ReadDir(filepath.Join(box.OutsideCatalog(w.d.P), ext.StagedDir)); len(staged) != 0 {
		t.Errorf("left in .staged: %v", staged)
	}
	lines := auditLines(t, w.d)
	plan, applied := lines[len(lines)-2], lines[len(lines)-1]
	if plan["op"] != "ext.stage" || allArgs(plan["args"].(map[string]any)) != "host=example.com ref=v2.0.0 step=plan" {
		t.Errorf("the plan's audit line: %v", plan)
	}
	if applied["op"] != "ext.stage" || allArgs(applied["args"].(map[string]any)) != "id="+helloID+" step=apply tree="+c.Digest {
		t.Errorf("the apply's audit line: %v", applied)
	}

	w2 := newValuesWorld(t)
	clones = w2.gitServes(commit)
	if p := w2.stagePlan(`{"url":"` + helloURL + `","ref":"main"}`); p.Consent == nil || !p.Consent.OK || p.Consent.Source.Ref != "main" {
		t.Errorf("a ref of its own: %+v", p.Consent)
	}
	if len(*clones) != 1 || !strings.Contains((*clones)[0], "--branch main -- "+helloURL+" ") {
		t.Errorf("clones: %q", *clones)
	}
}

// The operation takes a public https URL only, parsed as the CLI parses one; git never runs for anything else.
func TestAStageFromTheWebTakesAPublicHTTPSURLOnly(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.gitServes(strings.Repeat("cd", 20))
	for _, c := range []struct{ name, args, says string }{
		{"a path", `{"url":"/srv/outside-hello","step":"plan"}`, "only https URLs"},
		{"a relative path", `{"url":"outside-hello","step":"plan"}`, "only https URLs"},
		{"a file URL", `{"url":"file:///srv/outside-hello","step":"plan"}`, "only https URLs"},
		{"an ssh URL", `{"url":"ssh://git@example.com/acme/outside-hello","step":"plan"}`, "only https URLs"},
		{"an scp-like one", `{"url":"git@example.com:acme/outside-hello","step":"plan"}`, "only https URLs"},
		{"http", `{"url":"http://example.com/acme/outside-hello","step":"plan"}`, "only https URLs"},
		{"a user and password", `{"url":"https://u:p@example.com/acme/outside-hello","step":"plan"}`, "the URL:"},
		{"a query", `{"url":"` + helloURL + `?x=1","step":"plan"}`, "the URL:"},
		{"a bad ref", `{"url":"` + helloURL + `@-x","step":"plan"}`, "the URL:"},
		{"two refs", `{"url":"` + helloURL + `@v1","ref":"v2","step":"plan"}`, "the URL's @REF or ref, not both"},
		{"a bad ref of its own", `{"url":"` + helloURL + `","ref":"-x","step":"plan"}`, "the URL:"},
		{"no URL", `{"step":"plan"}`, "the URL must name"},
		{"a digest in the plan", `{"url":"` + helloURL + `","step":"plan","digest":"sha256:x"}`, "digest is for step apply only"},
		{"an id in the plan", `{"url":"` + helloURL + `","id":"outside-hello","step":"plan"}`, "id is for step apply only"},
		{"a URL in the apply", `{"url":"` + helloURL + `","id":"outside-hello","step":"apply","digest":"sha256:x"}`, "url and ref are for step plan only"},
		{"a bad id", `{"id":"../x","step":"apply","digest":"sha256:` + strings.Repeat("a", 64) + ":" + strings.Repeat("b", 64) + `"}`, "id must be"},
		{"no digest", `{"id":"outside-hello","step":"apply"}`, "step apply needs the digest of its plan"},
		{"a path field", `{"url":"` + helloURL + `","from":"/srv","step":"plan"}`, ""},
		// the CLI's own fields are in process only: the web names neither a tree on the box nor an unplanned apply
		{"an unplanned apply", `{"id":"outside-hello","step":"apply","digest":"sha256:` + strings.Repeat("a", 64) + `","unplanned":true}`, ""},
		{"the tree's digest alone", `{"id":"outside-hello","step":"apply","digest":"sha256:` + strings.Repeat("a", 64) + `"}`,
			"step apply needs the digest of its plan"},
		{"options set", `{"url":"` + helloURL + `","set":["a=b"],"step":"plan"}`, ""},
		{"no step", `{"url":"` + helloURL + `","step":"go"}`, "step is plan or apply"},
	} {
		a, line := w.ask("ext.stage", c.args)
		if a.OK || a.Error.Kind != KindBadRequest || !strings.Contains(line, c.says) {
			t.Errorf("%s: %s", c.name, line)
		}
	}
	for _, call := range w.h.Runner.Recorded() {
		if call.Cmd.Name == "git" {
			t.Errorf("git ran: %q", call.Cmd.Args)
		}
	}
	if op := catalog["ext.stage"]; op == nil || !op.Write || !op.Root || !op.Sensitive || !op.Plan || op.Timeout != configTimeout {
		t.Errorf("ext.stage is a sensitive planned write as root: %+v", op)
	}
}

// An id the outside catalog has is the CLI's refusal (Update replaces its tree).
func TestAStageOfAnIDTheCatalogHasIsRefusedWithTheCLIsWords(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.addHello("git", "main")
	w.gitServes(strings.Repeat("cd", 20))
	p := w.stagePlan(`{"url":"` + helloURL + `@v2.0.0"}`)
	if p.Consent == nil || p.Consent.OK || p.Digest != "" ||
		!strings.Contains(strings.Join(p.Consent.Problems, "; "), "outside-hello is already in the outside catalog. Run sudo abox ext update outside-hello --from SOURCE to replace its tree") {
		t.Errorf("the plan: %+v %+v", p, p.Consent)
	}
}

// The tree planned stays staged for a plan again.
func TestAStagesApplyIsOnlyItsPlan(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := (&fakeApply{}).on(w)
	w.gitServes(strings.Repeat("cd", 20))
	p := w.stagePlan(`{"url":"` + helloURL + `@v2.0.0"}`)
	staged := filepath.Join(box.OutsideCatalog(w.d.P), ext.StagedDir, p.Consent.Staged)
	for _, c := range []struct{ name, id, digest string }{
		{"another tree", helloID, "sha256:" + strings.Repeat("0", 64) + p.Digest[len(p.Consent.Digest):]},
		{"another plan", helloID, p.Consent.Digest + ":" + strings.Repeat("0", 64)},
		{"another id", "docker", p.Digest},
	} {
		a, line := w.ask("ext.stage", `{"id":"`+c.id+`","step":"apply","digest":"`+c.digest+`"}`)
		if a.OK || a.Error.Kind != KindConflict || len(f.sources) != 0 {
			t.Errorf("%s: %s", c.name, line)
		}
		if _, err := os.Stat(filepath.Join(box.OutsideCatalog(w.d.P), helloID)); !os.IsNotExist(err) {
			t.Errorf("%s: installed: %v", c.name, err)
		}
		if _, err := os.Stat(staged); err != nil {
			t.Errorf("%s: the staged tree is gone: %v", c.name, err)
		}
	}
	w.planThenApply("ext.add", `{"id":"mise"}`)
	f.sources = nil
	a, line := w.ask("ext.stage", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`"}`)
	if a.OK || a.Error.Kind != KindConflict || len(f.sources) != 0 || !strings.Contains(line, "Plan it again") {
		t.Errorf("a changed configuration: %s", line)
	}
	if _, err := os.Stat(staged); err != nil {
		t.Errorf("the staged tree did not go back: %v", err)
	}
	p = w.stagePlan(`{"url":"` + helloURL + `@v2.0.0"}`)
	if a, line := w.ask("ext.stage", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`"}`); !a.OK {
		t.Errorf("planned again: %s", line)
	}
	w3 := newValuesWorld(t)
	f3 := (&fakeApply{err: os.ErrClosed}).on(w3)
	w3.gitServes(strings.Repeat("cd", 20))
	p = w3.stagePlan(`{"url":"` + helloURL + `@v2.0.0"}`)
	before := w3.adminText()
	if a, line := w3.ask("ext.stage", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`"}`); a.OK || len(f3.sources) != 1 {
		t.Errorf("an apply that did not start: %s", line)
	}
	if _, err := os.Stat(filepath.Join(box.OutsideCatalog(w3.d.P), helloID)); !os.IsNotExist(err) || w3.adminText() != before {
		t.Errorf("an apply that did not start left the tree or the file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(box.OutsideCatalog(w3.d.P), ext.StagedDir, p.Consent.Staged)); err != nil {
		t.Errorf("the tree did not go back to the staged trees: %v", err)
	}
}

// A root-equivalent tree's apply needs allow_root_equivalent; refused, the tree stays staged.
func TestARootEquivalentStagesApplyNeedsItsConsent(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := (&fakeApply{}).on(w)
	v2 := fixtureDir(t, "outside-hello-v2")
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" && slices.Contains(c.Args, "clone") }).Responds(func(c sys.Cmd) sys.Result {
		dest := c.Args[len(c.Args)-1]
		if err := os.CopyFS(dest, os.DirFS(v2)); err != nil {
			return sys.Result{ExitCode: 128, Stderr: []byte("fatal: " + err.Error())}
		}
		manifest := filepath.Join(dest, ext.ManifestFile)
		data, _ := os.ReadFile(manifest)
		data = bytes.Replace(data, []byte(`"data":`), []byte(`"requires": ["docker"], "capabilities": {"docker": {}}, "data":`), 1)
		if err := os.WriteFile(manifest, data, 0o644); err != nil {
			return sys.Result{ExitCode: 128, Stderr: []byte("fatal: " + err.Error())}
		}
		return sys.Result{}
	})
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" && slices.Contains(c.Args, "rev-parse") }).Prints(strings.Repeat("cd", 20) + "\n")
	p := w.stagePlan(`{"url":"` + helloURL + `@v2.0.0"}`)
	if c := p.Consent; c == nil || !c.OK || c.Risk == nil || c.Risk.Level != ext.RiskRoot || p.Digest == "" {
		t.Fatalf("the plan: %+v %+v", p, p.Consent)
	}
	apply := `{"id":"` + helloID + `","step":"apply","digest":"` + p.Digest + `"`
	a, line := w.ask("ext.stage", apply+`}`)
	if a.OK || a.Error.Kind != KindRefused || a.Error.Detail != helloID+" is root-equivalent, so its apply needs allow_root_equivalent. Its consent shows why" || len(f.sources) != 0 {
		t.Fatalf("without its consent: %s", line)
	}
	if _, err := os.Stat(filepath.Join(box.OutsideCatalog(w.d.P), ext.StagedDir, p.Consent.Staged)); err != nil {
		t.Fatalf("the tree did not go back to the staged trees: %v", err)
	}
	if a, line := w.ask("ext.stage", apply+`,"allow_root_equivalent":true}`); !a.OK || len(f.sources) != 1 {
		t.Errorf("with it: %s", line)
	}
}
