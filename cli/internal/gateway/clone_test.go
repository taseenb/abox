package gateway

import (
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

// A clone (or a fetch) the gateway cannot serve gets a line that names the fix, which git shows as remote: before its
// "returned error": a repository the box does not configure, a host that refuses with its hint, a
// host's failure without one, and a host that does not answer. The refused credential's line is S1's (gateway_test.go).
func TestAClonesRefusalNamesItsFix(t *testing.T) {
	r := newRig(t, contracttest.FakePassword, "")
	lsRemote := func(slug, want string) {
		t.Helper()
		if out, err := r.try(r.dir, "ls-remote", r.url(slug)); err == nil || !strings.Contains(out, "remote: abox: ") || !strings.Contains(out, want) {
			t.Errorf("git ls-remote %s: %v\n%s", slug, err, out)
		}
	}
	lsRemote("other/repo", "other/repo is not one of the box's repositories. From your computer, run abox repos add other/repo.")
	r.host.Errors = map[string]contracttest.FakeError{"/repo/credential": {Kind: "refused", Error: "no credential",
		Hint: "The box has no GitHub credential. From your computer, run abox github app to give it one."}}
	lsRemote(testSlug, "The box has no GitHub credential. From your computer, run abox github app to give it one.")
	r.host.Errors = map[string]contracttest.FakeError{"/repo/credential": {Kind: "transient", Error: "the host is busy"}}
	lsRemote(testSlug, "the host is busy. "+fromHome)
	r.host.Errors = nil
	if err := os.Remove(r.sock); err != nil {
		t.Fatal(err)
	}
	lsRemote(testSlug, "remote: abox: the box's repo host failed. "+fromHome)
}
