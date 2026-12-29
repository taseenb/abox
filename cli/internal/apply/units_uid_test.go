package apply

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// A verb that made its paths without looking the service account up (auth use) still renders the account's uid, from
// the account database; only a missing account refuses.
func TestAUnitLooksTheServiceAccountsUidUpWhenThePathsLackIt(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "github_token")
	delete(w.env, "ABOX_TEST")
	w.b.P.UID = ""
	asked := ""
	w.b.LookupAccount = func(name string) (box.Account, bool) {
		asked += name + " "
		if name == w.b.P.User {
			return box.Account{UID: "1999", Group: w.b.P.Group, Home: w.b.P.Home}, true
		}
		return box.Account{}, false
	}
	w.b.forgetAgents()
	out, err := w.b.RenderUnit(filepath.Join(repo(t), "systemd", "abox-agentd.service"))
	if err != nil {
		t.Fatalf("the service account's uid was not looked up: %v", err)
	}
	if !strings.Contains(string(out), "1999") || strings.Contains(string(out), "__ABOX_UID__") {
		t.Errorf("the unit does not carry the looked-up uid:\n%s", out)
	}
	if !strings.Contains(asked, w.b.P.User+" ") {
		t.Errorf("asked %q", asked)
	}

	w.b.LookupAccount = func(string) (box.Account, bool) { return box.Account{}, false }
	w.b.forgetAgents()
	if _, err := w.b.RenderUnit(filepath.Join(repo(t), "systemd", "abox-agentd.service")); err == nil ||
		!strings.Contains(err.Error(), "the service account abox has no uid") {
		t.Errorf("a missing account: %v", err)
	}
}
