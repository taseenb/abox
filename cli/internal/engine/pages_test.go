package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A page is placed at /etc/abox/pages/ID/ (root's, 0755/0644), journaled and summarized (title and operations; harness
// true only for a harness's page); an update's dropped file goes; a removal leaves no folder or entry.
func TestAPageIsPlacedAndRemoved(t *testing.T) {
	w := newExtWorld(t)
	hello := filepath.Join(w.catalog, "hello")
	if err := sys.CopyTree(filepath.Join(w.catalog, "pages", "hello"), hello); err != nil {
		t.Fatal(err)
	}
	if err := w.e.Load(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	d := w.desired(`{"extensions": {"hello": {}}}`)
	changes, err := w.e.Plan(d)
	if err != nil || len(changes) != 1 || strings.Join(changes[0].Lines, "\n") !=
		"+ file /etc/abox/pages/hello/app.js\n+ file /etc/abox/pages/hello/index.html" {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	w.mustApply(d)

	dir := filepath.Join(w.p.Etc, "pages", "hello")
	for path, want := range map[string]os.FileMode{
		filepath.Join(w.p.Etc, "pages"): os.ModeDir | 0o755, dir: os.ModeDir | 0o755,
		filepath.Join(dir, "index.html"): 0o644, filepath.Join(dir, "app.js"): 0o644,
	} {
		if info, err := os.Lstat(path); err != nil || info.Mode() != want {
			t.Errorf("%s: %v %v, want %v", path, info, err, want)
		}
	}
	src, _ := os.ReadFile(filepath.Join(hello, "web", "index.html"))
	if got := w.read(filepath.Join(dir, "index.html")); got != string(src) {
		t.Errorf("index.html: %q", got)
	}
	j := w.state()["hello"].Journal
	for _, en := range []struct{ kind, key string }{{ext.KindPage, "hello"}, {ext.KindFile, "/etc/abox/pages/hello/app.js"},
		{ext.KindFile, "/etc/abox/pages/hello/index.html"}} {
		if !j.Has(en.kind, en.key) {
			t.Errorf("the journal lacks %s %s: %+v", en.kind, en.key, j)
		}
	}
	sum := w.read(filepath.Join(w.p.Etc, SummaryFile))
	if !strings.Contains(sum, `"page": {
        "title": "Hello",
        "ops": [
          "ext.status"
        ]
      }`) || strings.Contains(sum, "doctype") || strings.Contains(sum, `"harness"`) {
		t.Errorf("summary:\n%s", sum)
	}
	if changes, err := w.e.Plan(d); err != nil || len(changes) != 0 {
		t.Fatalf("a second plan: %+v %v", changes, err)
	}

	if err := os.Remove(filepath.Join(hello, "web", "app.js")); err != nil {
		t.Fatal(err)
	}
	if err := w.e.Load(); err != nil {
		t.Fatal(err)
	}
	w.mustApply(d)
	if _, err := os.Lstat(filepath.Join(dir, "app.js")); !os.IsNotExist(err) {
		t.Errorf("the dropped app.js: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "index.html")); err != nil {
		t.Errorf("index.html after the update: %v", err)
	}
	if j := w.state()["hello"].Journal; j.Has(ext.KindFile, "/etc/abox/pages/hello/app.js") || !j.Has(ext.KindPage, "hello") {
		t.Errorf("the journal after the update: %+v", j)
	}

	w.mustApply(w.desired(`{"extensions": {}}`))
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("the page's folder after the removal: %v", err)
	}
	if _, ok := w.state()["hello"]; ok {
		t.Errorf("hello is still recorded")
	}
	if _, err := os.Lstat(filepath.Join(w.p.Etc, SummaryFile)); !os.IsNotExist(err) {
		t.Errorf("the summary after the removal: %v", err)
	}
}

// An update dropping a page's subfolder takes the folder too.
func TestAPagesDroppedSubfolderGoes(t *testing.T) {
	w := newExtWorld(t)
	hello := filepath.Join(w.catalog, "hello")
	if err := sys.CopyTree(filepath.Join(w.catalog, "pages", "hello"), hello); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(hello, "web", "sub", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hello, "web", "sub", "deep", "x.js"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.e.Load(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	d := w.desired(`{"extensions": {"hello": {}}}`)
	w.mustApply(d)
	dir := filepath.Join(w.p.Etc, "pages", "hello")
	if _, err := os.Lstat(filepath.Join(dir, "sub", "deep", "x.js")); err != nil {
		t.Fatalf("sub/deep/x.js: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(hello, "web", "sub")); err != nil {
		t.Fatal(err)
	}
	if err := w.e.Load(); err != nil {
		t.Fatal(err)
	}
	w.mustApply(d)
	if _, err := os.Lstat(filepath.Join(dir, "sub")); !os.IsNotExist(err) {
		t.Errorf("the dropped subfolder: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "index.html")); err != nil {
		t.Errorf("index.html after the update: %v", err)
	}
}

// Only the admin tree's harness's page is marked harness (may write the tree); another trusted harness's page is not.
func TestOnlyTheActiveHarnesssPageWritesItsTree(t *testing.T) {
	m := &ext.Manifest{ID: "h1", Name: "H1", Origin: ext.OriginAbox, Page: []string{"index.html"},
		Provides: map[string]ext.Provide{ext.HarnessContract: {}}}
	if !ext.IsHarness(m) {
		t.Fatal("the fixture is not a harness")
	}
	if p := summaryPage(m, "h1"); p == nil || !p.Harness {
		t.Errorf("the active harness's page: %+v", p)
	}
	if p := summaryPage(m, "h2"); p == nil || p.Harness {
		t.Errorf("an inactive harness's page: %+v", p)
	}
}

// The page that writes the box's admin tree is its keeper's: the default's when it keeps one, else (a default that keeps
// none, OpenCode's tree beside a Claude default) the installed harness's that does; never two pages.
func TestTheAdminTreesKeeperWritesItFromItsPage(t *testing.T) {
	state := ext.State{}
	for _, id := range []string{"opencode", "claude-code"} {
		data, err := os.ReadFile("../../../extensions/" + id + "/extension.json")
		if err != nil {
			t.Fatal(err)
		}
		state[id] = ext.Installed{Origin: ext.OriginAbox, Status: ext.StatusInstalled, Manifest: data}
	}
	if keeps := func(id string) bool {
		m, _ := ext.Parse(state[id].Manifest, id)
		return m.HarnessProfile().Admin != nil
	}; !keeps("opencode") || keeps("claude-code") {
		t.Fatal("the fixture: OpenCode keeps the admin tree, Claude none")
	}
	for active, want := range map[string]string{"opencode": "opencode", "claude-code": "opencode", "": "opencode"} {
		if got := adminTreeHarness(state, active); got != want {
			t.Errorf("default %q: the tree's harness %q, want %q", active, got, want)
		}
	}
	delete(state, "opencode")
	if got := adminTreeHarness(state, "claude-code"); got != "" {
		t.Errorf("no harness keeps a tree: %q", got)
	}
}

// Every release harness's page reads its own sign-in (own_harness), whether or not it keeps the admin tree: Claude's
// real manifest keeps none, so its page has own_harness and not harness. An outside extension's page, or a page that is
// no harness's, has neither.
func TestAHarnesssPageReadsItsOwnSignInWithoutTheAdminTree(t *testing.T) {
	data, err := os.ReadFile("../../../extensions/claude-code/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	claude, err := ext.Parse(data, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	// the catalog's load reads the page's files (web/), which Parse does not
	claude.Origin, claude.Page = ext.OriginAbox, []string{ext.PageIndex}
	if !ext.IsHarness(claude) || claude.HarnessProfile().Admin != nil {
		t.Fatal("the fixture: Claude is a harness with no admin tree")
	}
	// on a box with OpenCode beside it, the admin tree is OpenCode's; on a box with Claude alone, none keeps one
	for _, admin := range []string{"opencode", ""} {
		p := summaryPage(claude, admin)
		if p == nil || !p.OwnHarness || p.Harness {
			t.Errorf("Claude's page (the admin tree's harness %q): %+v", admin, p)
		}
	}
	tree := &ext.Manifest{ID: "h1", Name: "H1", Origin: ext.OriginAbox, Page: []string{"index.html"}, Provides: map[string]ext.Provide{ext.HarnessContract: {}}}
	if p := summaryPage(tree, "h1"); p == nil || !p.OwnHarness || !p.Harness {
		t.Errorf("the admin tree's harness's page: %+v", p)
	}
	outside := &ext.Manifest{ID: "h4", Name: "H4", Origin: ext.OriginOutside, Page: []string{"index.html"}, Provides: map[string]ext.Provide{ext.HarnessContract: {}}}
	other := &ext.Manifest{ID: "x", Name: "X", Origin: ext.OriginAbox, Page: []string{"index.html"}}
	for _, m := range []*ext.Manifest{outside, other} {
		if p := summaryPage(m, m.ID); p == nil || p.OwnHarness || p.Harness {
			t.Errorf("%s's page: %+v", m.ID, p)
		}
	}
}

// A harness's page names its subscription provider, the one whose key it may seal, default or not; any other page none.
func TestAHarnesssPageNamesItsSubscriptionProvider(t *testing.T) {
	sub := ext.Provide{Subscription: &ext.Subscription{Provider: "anthropic"}}
	m := &ext.Manifest{ID: "h1", Name: "H1", Origin: ext.OriginAbox, Page: []string{"index.html"}, Provides: map[string]ext.Provide{ext.HarnessContract: sub}}
	if p := summaryPage(m, "h2"); p == nil || p.Subscription != "anthropic" {
		t.Errorf("a harness's page: %+v", p)
	}
	none := &ext.Manifest{ID: "h3", Name: "H3", Origin: ext.OriginAbox, Page: []string{"index.html"}, Provides: map[string]ext.Provide{ext.HarnessContract: {}}}
	if p := summaryPage(none, "h3"); p == nil || p.Subscription != "" {
		t.Errorf("a harness with no subscription: %+v", p)
	}
	outside := &ext.Manifest{ID: "h4", Name: "H4", Origin: ext.OriginOutside, Page: []string{"index.html"}, Provides: map[string]ext.Provide{ext.HarnessContract: sub}}
	if p := summaryPage(outside, "h4"); p == nil || p.Subscription != "" {
		t.Errorf("an outside extension is no harness: %+v", p)
	}
}
