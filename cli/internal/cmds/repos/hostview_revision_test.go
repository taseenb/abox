package repos_test

import (
	"testing"

	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

// The view keeps a row by its about and repo, never by its name, and its mode is health's auth alone. A revision-1
// provider's rows (no about) are none of the view's: the doctor prints them as given.
func TestTheHostViewKeepsRowsByTheirSubject(t *testing.T) {
	w := newWorld(t)
	w.connectedWith("", []string{"acme/web"}, "forge_app_key")
	w.host.Health = contracttest.FakeHealth{Auth: "installation", Login: "abox-test[bot]"}
	w.host.Checks = []contracttest.FakeCheck{
		{Name: "the key", Level: "fail", Text: "the key was revoked", About: "credential"},
		{Name: "reach of acme/web", Level: "ok", Text: "can push", About: "access", Repo: "acme/web"},
		{Name: "forge access acme/api", Level: "fail", Text: "a revision-1 row: not the view's"},
	}
	code, out, errOut := w.reposHost()
	want := "forge: installation mode, acting as abox-test[bot]\n" +
		"  ✗ forge_app_key  refused: the key was revoked\n" +
		"  ✓ acme/web       can push\n"
	if code != 0 || out != want {
		t.Fatalf("exit %d\n got %q\nwant %q\nerr %q", code, out, want, errOut)
	}
}
