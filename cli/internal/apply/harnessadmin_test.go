package apply

import (
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
)

// The box's admin tree is its first harness's that keeps one, its default first: OpenCode's beside a Claude default
// (Claude keeps none), which config sync, the backup and the admin's check then keep; only OpenCode renders with it.
func TestTheAdminTreeIsTheHarnessThatKeepsOne(t *testing.T) {
	w := newWorld(t, `{"schema_version":4}`)
	clitest.TwoHarnesses(t, w.root, clitest.ReleaseHarness("claude-code"), clitest.ReleaseHarness("opencode"))
	deployed := filepath.Join(w.b.P.Etc, "opencode-admin")
	p := w.b.P
	p.Tree = repo(t) // the release's catalog (AdminDirOf reads the installed tree's)
	if got := AdminDirOf(w.b.S.FS, p); got != "opencode" {
		t.Errorf("AdminDirOf: %q", got)
	}
	if got := w.b.AdminDeployed(); got != deployed {
		t.Errorf("AdminDeployed: %q", got)
	}
	cat, _ := Catalog(w.b.S.FS, w.b.Src, w.b.P)
	set := &AdminSet{Root: filepath.Join(w.root, "home", "tester", ".abox", "opencode")}
	if tree, dir := w.b.adminFor(cat["opencode"], set); tree == nil || tree.Root != set.Root || dir != deployed {
		t.Errorf("OpenCode's admin: %+v %q", tree, dir)
	}
	if tree, dir := w.b.adminFor(cat["claude-code"], set); tree != nil || dir != "" {
		t.Errorf("Claude's admin: %+v %q", tree, dir)
	}

	one := newWorld(t, `{"schema_version":4}`)
	clitest.ActiveHarness(t, one.root, clitest.ReleaseHarness("claude-code"), clitest.ReleaseUnit("claude-code"))
	p = one.b.P
	p.Tree = repo(t)
	if got := AdminDirOf(one.b.S.FS, p); got != "" {
		t.Errorf("Claude alone: %q", got)
	}
}

// The model catalog answers for the harness asked: the default's with none, another harness the configuration holds by
// its id (its own export and env_prefixes), a release harness the box does not hold yet by its manifest (an install's
// added one), none for an id that is no release harness.
func TestTheCatalogAnswersPerHarness(t *testing.T) {
	w := newWorld(t, `{"schema_version":4}`)
	clitest.TwoHarnesses(t, w.root, clitest.ReleaseHarness("opencode"), clitest.ReleaseHarness("claude-code"))
	cat, _ := Catalog(w.b.S.FS, w.b.Src, w.b.P)
	for asked, want := range map[string]string{"": "opencode", "opencode": "opencode", "claude-code": "claude-code", "nope": ""} {
		id, _, prefixes := w.b.catalogHarness(asked)
		if id != want {
			t.Errorf("%q: %q", asked, id)
		}
		if want != "" && len(prefixes) != len(cat[want].HarnessProfile().EnvPrefixes) {
			t.Errorf("%q: prefixes %v", asked, prefixes)
		}
	}
	one := newWorld(t, `{"schema_version":4}`)
	clitest.ActiveHarness(t, one.root, clitest.ReleaseHarness("opencode"), clitest.ReleaseUnit("opencode"))
	for asked, want := range map[string]string{"claude-code": "claude-code", "github": "", "nope": ""} {
		if id, _, _ := one.b.catalogHarness(asked); id != want {
			t.Errorf("OpenCode alone, %q: %q", asked, id)
		}
	}
	got := ""
	w.b.Cat.Harness = func(asked string) (string, string, []string) { got = asked; return "", "", nil }
	w.b.catalogOf("claude-code").Ask(box.CatalogQuery{})
	if got != "claude-code" {
		t.Errorf("catalogOf asked %q", got)
	}
}
