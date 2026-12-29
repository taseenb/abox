package diag

import (
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

const twoRepos = `[{"slug":"o/pub","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"o/priv","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true}]`

func credentialsThenVisibility(d *Doctor) { d.checkCredentials(); d.checkVisibility() }

// visibilityWorld: the two repositories enabled, the repo host answering for those listed (private: true for priv).
func visibilityWorld(t *testing.T, private map[string]bool) *doctorWorld {
	w := newDoctorWorld(t)
	w.write("etc/abox/config.json", reposConfig(twoRepos), 0o644)
	for slug, p := range private {
		w.host.Repos = append(w.host.Repos, contracttest.FakeRepo{Slug: slug, DefaultBranch: "main", Private: p})
	}
	return w
}

// The repo host's repo says each enabled repository's visibility; as root the cache is refreshed.
func TestCheckVisibilityWarnsOfAMix(t *testing.T) {
	w := visibilityWorld(t, map[string]bool{"o/pub": false, "o/priv": true})
	w.d.root = true
	checks := w.checkup(credentialsThenVisibility).Checks
	if asked := strings.Join(w.asked("/repo"), " "); !strings.Contains(asked, "/repo?slug=o%2Fpub") || !strings.Contains(asked, "/repo?slug=o%2Fpriv") {
		t.Errorf("repo asked: %s", asked)
	}
	last := checks[len(checks)-1]
	if last != warn("repository visibility", box.VisibilityWarning+" Public: o/pub; private: o/priv.") {
		t.Errorf("got %+v", last)
	}
	data, err := os.ReadFile(box.RepoVisibilityFile(w.p))
	if err != nil || !strings.Contains(string(data), `"o/priv": {`) {
		t.Errorf("cache %v %s", err, data)
	}
}

func TestCheckVisibilityOneKind(t *testing.T) {
	w := visibilityWorld(t, map[string]bool{"o/pub": true, "o/priv": true})
	checks := w.checkup(credentialsThenVisibility).Checks
	if last := checks[len(checks)-1]; last != ok("repository visibility", "every enabled repository is private") {
		t.Errorf("private: %+v", last)
	}
	if _, err := os.Stat(box.RepoVisibilityFile(w.p)); !os.IsNotExist(err) {
		t.Errorf("not root wrote the cache: %v", err)
	}

	// o/priv not served (exists: false) is not known
	w = visibilityWorld(t, map[string]bool{"o/pub": false})
	checks = w.checkup(credentialsThenVisibility).Checks
	if last := checks[len(checks)-1]; last != ok("repository visibility", "every enabled repository the repo host answered for is public (not known: o/priv)") {
		t.Errorf("unknown: %+v", last)
	}

	w = visibilityWorld(t, map[string]bool{"o/pub": false})
	w.write("var/lib/abox/repo-visibility.json", `{"schema":1,"repos":{"o/priv":{"visibility":"private","checked":"x"}}}`, 0o644)
	checks = w.checkup(credentialsThenVisibility).Checks
	if last := checks[len(checks)-1]; last.Status != StatusWarn || last.Name != "repository visibility" {
		t.Errorf("cached: %+v", last)
	}

	// a refusal says nothing of the visibility
	w = visibilityWorld(t, nil)
	w.host.SlugErrors = map[string]contracttest.FakeError{"o/pub": {Kind: "refused", Error: "the GitHub App is not installed on o/pub"}}
	for _, c := range w.checkup(credentialsThenVisibility).Checks {
		if c.Name == "repository visibility" {
			t.Errorf("nothing known: %+v", c)
		}
	}
}

func TestCheckVisibilityInAppMode(t *testing.T) {
	w := appWorld(t)
	checks := w.checkup(func(d *Doctor) { d.checkCredentials(); d.checkRepos(); d.checkVisibility() }).Checks
	if got := only(checks, "repository visibility"); len(got) != 1 || got[0] != ok("repository visibility", "every enabled repository is private") {
		t.Errorf("got %+v", got)
	}
	// one repo per enabled repository, shared by "not watched" and the visibility
	if asked := w.asked("/repo"); len(asked) != 1 {
		t.Errorf("repo asked: %q", asked)
	}
}
