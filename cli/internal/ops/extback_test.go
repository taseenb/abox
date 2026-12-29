package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
)

func (w *credWorld) updateTo(args string) *ExtUpdatePlan {
	w.t.Helper()
	p := w.updatePlan(args)
	if p.Consent == nil || !p.Consent.OK {
		w.t.Fatalf("the plan of %s: %+v", args, p)
	}
	if a, line := w.ask("ext.update", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`"}`); !a.OK {
		w.t.Fatalf("apply: %s", line)
	}
	return p
}

func (w *credWorld) prevStatus() *extflow.Prev {
	w.t.Helper()
	a, line := w.ask("ext.status", `{"id":"`+helloID+`"}`)
	if !a.OK {
		w.t.Fatalf("ext.status: %s", line)
	}
	return a.Result.(*extflow.Status).Extensions[0].Previous
}

// The tree an update replaced is kept (whatever its apply did), and --back swaps it in with the same plan and
// consent; the tree it replaced is then the previous one, so --back again goes forward.
func TestAnUpdateKeepsThePreviousTreeAndBackSwapsItIn(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := w.addHello("git", "main")
	before := ext.DigestFiles(treeFiles(t, w.helloTree()))
	w.gitServes(strings.Repeat("cd", 20))
	if p := w.prevStatus(); p != nil {
		t.Fatalf("a previous tree before any update: %+v", p)
	}

	up := w.updateTo(`{"id":"` + helloID + `"}`)
	cat := box.OutsideCatalog(w.d.P)
	if got := ext.DigestFiles(treeFiles(t, filepath.Join(ext.PrevTree(cat, helloID), ext.OutsideTree))); got != before {
		t.Fatalf("the previous tree is %s, the installed one was %s", got, before)
	}
	p := w.prevStatus()
	if p == nil || p.Version != "1.0.0" || p.Date() == "an unknown day" {
		t.Fatalf("ext.status's previous tree: %+v", p)
	}

	back := w.updatePlan(`{"id":"` + helloID + `","back":true}`)
	c := back.Consent
	if c == nil || !c.OK || c.Version != "1.0.0" || c.Digest != before || c.Diff == nil || c.Diff.FromVersion != "2.0.0" ||
		c.Back != "back to 1.0.0 (the tree kept from before the update of "+p.Date()+")" {
		t.Fatalf("the back plan: %+v", back)
	}
	if c.Source == nil || c.Source.Location != "https://example.com/acme/outside-hello" || c.Source.Ref != "main" {
		t.Errorf("the back plan's source: %+v", c.Source)
	}
	if a, line := w.ask("ext.update", `{"id":"`+helloID+`","step":"apply","digest":"`+back.Digest+`"}`); !a.OK || len(f.sources) != 2 {
		t.Fatalf("back's apply: %s", line)
	}
	if got := ext.DigestFiles(treeFiles(t, w.helloTree())); got != before {
		t.Errorf("after --back the catalog's tree is %s, not %s", got, before)
	}
	if p := w.prevStatus(); p == nil || p.Version != "2.0.0" {
		t.Errorf("after --back the previous tree: %+v", p)
	}
	data, err := os.ReadFile(filepath.Join(cat, helloID, ext.SourceFile))
	if src, perr := ext.ParseSource(data); err != nil || perr != nil || src.Digest != before || src.Ref != "main" {
		t.Errorf("source.json after --back: %+v %v %v", src, err, perr)
	}

	// --back twice goes forward again
	fwd := w.updatePlan(`{"id":"` + helloID + `","back":true}`)
	if fwd.Consent == nil || fwd.Consent.Digest != up.Consent.Digest || fwd.Consent.Version != "2.0.0" {
		t.Errorf("--back again: %+v", fwd.Consent)
	}
}

func TestBackRefusals(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.addHello("git", "main")
	for _, c := range []struct {
		name, args string
		kind       Kind
		says       string
	}{
		{"no previous tree", `{"id":"` + helloID + `","back":true,"step":"plan"}`, KindRefused,
			helloID + " has no previous tree: none was kept, or an apply after the update settled it. Run sudo abox ext update " + helloID + " --ref REF to fetch a ref"},
		{"with a ref", `{"id":"` + helloID + `","back":true,"ref":"v1","step":"plan"}`, KindBadRequest, "takes no ref"},
		{"a release extension", `{"id":"docker","back":true,"step":"plan"}`, KindBadRequest, "abox's own extension"},
	} {
		if a, line := w.ask("ext.update", c.args); a.OK || a.Error.Kind != c.kind || !strings.Contains(line, c.says) {
			t.Errorf("%s: %s", c.name, line)
		}
	}
}
