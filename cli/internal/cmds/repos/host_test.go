package repos_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

func (w *world) reposHost(args ...string) (int, string, string) {
	w.t.Helper()
	w.reset(nil)
	w.h.Env.IsRoot = func() bool { return true }
	return w.runAs(append([]string{"repos", "host"}, args...)...)
}

// installedForge records forge (the fake host's extension) with manifest's keys after its id, version and name.
func (w *world) installedForge(keys string) {
	w.t.Helper()
	w.write(filepath.Join(w.root, "etc", "abox", "instance.json"), []byte(`{"schema": "abox/instance@1", "schema_version": 1,
  "extensions": {"forge": {"v": 3, "origin": "outside", "version": "1.0.0", "status": "ok",
    "manifest": {"id": "forge", "version": "1.0.0", "name": "Forge", "description": "d"`+keys+`}}}}`), 0o644)
}

// abox repos host prints the repository host's view, whichever extension provides it (abox github's default read).
func TestReposHostPrintsTheHostsView(t *testing.T) {
	w := newWorld(t)
	w.connectedWith("", []string{"acme/web"}, "forge_app_key")
	w.host.Health = contracttest.FakeHealth{Auth: "app", Login: "abox-test[bot]"}
	w.host.Checks = []contracttest.FakeCheck{{Name: "forge access acme/web", Level: "ok", Text: "can push as abox-test[bot]", About: "access", Repo: "acme/web"}}
	code, out, errOut := w.reposHost()
	want := "forge: app mode, acting as abox-test[bot]\n  ✓ forge_app_key  sealed\n  ✓ acme/web       can push as abox-test[bot]\n"
	if code != 0 || out != want {
		t.Fatalf("exit %d\n got %q\nwant %q\nerr %q", code, out, want, errOut)
	}
	if code, _, errOut := w.reposHost("bogus"); code != 2 || !strings.Contains(errOut, "repos host takes no arguments") {
		t.Errorf("bogus: %d %q", code, errOut)
	}
}

// A host whose options use no credential is connected: no credential row, and no "Run ." line.
func TestAHostWithNoCredentialIsConnected(t *testing.T) {
	w := newWorld(t)
	w.installedForge(`, "ops": {"status": {"summary": "s"}}`)
	w.host.Health = contracttest.FakeHealth{Auth: "token", Login: "octo"}
	code, out, errOut := w.reposHost()
	want := "forge: token mode, acting as octo\n  No repository yet. Run sudo abox repos add OWNER/REPO.\n"
	if code != 0 || out != want {
		t.Fatalf("exit %d\n got %q\nwant %q\nerr %q", code, out, want, errOut)
	}
	if code, out, _ := w.reposHost("--json"); code != 0 || !strings.Contains(out, `"connected":true`) || strings.Contains(out, `"credential"`) {
		t.Errorf("--json: %d %s", code, out)
	}
}

// A host not connected yet names its declared setup's command (its word's setup verb, else ext setup ID).
func TestANotConnectedHostNamesItsDeclaredSetup(t *testing.T) {
	w := newWorld(t)
	w.installedForge(`,
      "ops": {"set_key": {"summary": "s", "write": true, "seals": ["forge_key"], "args": {"key": {"type": "secret", "description": "d"}}}},
      "credentials": {"forge_key": {"supplied": true, "set_by": "set_key"}},
      "setup": {"title": "Connect Forge", "choose": "How?", "choices": [{"label": "A key", "steps": [{"op": "set_key", "ask": ["key"]}]}]}`)
	code, out, errOut := w.reposHost()
	if want := "forge: not connected yet. Run sudo abox ext setup forge.\n"; code != 0 || out != want {
		t.Fatalf("exit %d\n got %q\nwant %q\nerr %q", code, out, want, errOut)
	}
}

// A host with no credential whose check refuses one (a revision-2 row about the credential) shows the refusal on a row
// named by the host, as an auth refusal does; it is no nil credential.
func TestAHostWithNoCredentialShowsACredentialRefusal(t *testing.T) {
	w := newWorld(t)
	w.installedForge(`, "ops": {"status": {"summary": "s"}}`)
	w.host.Health = contracttest.FakeHealth{Auth: "token", Login: "octo"}
	w.host.Checks = []contracttest.FakeCheck{{Name: "the token", Level: "fail", Text: "the token was revoked", About: "credential"}}
	code, out, errOut := w.reposHost()
	if code != 0 || !strings.Contains(out, "✗ forge") || !strings.Contains(out, "refused: the token was revoked") {
		t.Fatalf("exit %d\n got %q\nerr %q", code, out, errOut)
	}
}

// A host that is away says nothing of the credential: the view keeps the mode, the login and the sealed credential, and its
// one row says why the repositories are not checked.
func TestTheHostViewOfAHostThatIsAway(t *testing.T) {
	for _, kind := range []string{"transient", "rate"} {
		w := newWorld(t)
		w.installedForge(`, "ops": {"status": {"summary": "s"}}`)
		w.host.Health = contracttest.FakeHealth{Auth: "token", Login: "octo"}
		w.host.Errors = map[string]contracttest.FakeError{"/checks": {Kind: kind, Error: "it is away", Hint: "Forge is away. Try again later"}}
		code, out, errOut := w.reposHost()
		if code != 0 || !strings.Contains(out, "token mode, acting as octo") || !strings.Contains(out, "not checked: Forge is away. Try again later") ||
			strings.Contains(out, "refused") {
			t.Errorf("%s: exit %d\n got %q\nerr %q", kind, code, out, errOut)
		}
	}
}

// A host whose health fails too: the mode is the one the sealed credential is for ("the configured mode" named nothing).
func TestTheHostViewNamesTheModeWithoutHealth(t *testing.T) {
	for mode, credential := range map[string]string{"app": "forge_app_key", "token": "forge_token"} {
		w := newWorld(t)
		w.connectedWith(mode, nil, credential)
		w.host.Errors = map[string]contracttest.FakeError{"/health": {Kind: "transient", Error: "it is away", Hint: "Forge is away. Try again later"}}
		code, out, errOut := w.reposHost()
		if code != 0 || !strings.HasPrefix(out, "forge: "+mode+" mode\n") || !strings.Contains(out, "not checked: Forge is away. Try again later") {
			t.Errorf("exit %d\n got %q\nerr %q", code, out, errOut)
		}
	}
}
