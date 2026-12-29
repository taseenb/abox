package repos_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// connected records the fake host's extension (forge) as the first-party code host's: an App key used in app mode, a
// token in token mode, each set by its op; mode "" is the default (app). sealed: the credentials sealed.
func (w *world) connected(mode string, sealed ...string) {
	w.connectedWith(mode, nil, sealed...)
}

// connectedWith is connected with the deployed configuration's repositories.
func (w *world) connectedWith(mode string, repos []string, sealed ...string) {
	w.t.Helper()
	w.write(filepath.Join(w.root, "etc", "abox", "instance.json"), []byte(`{"schema": "abox/instance@1", "schema_version": 1,
  "extensions": {"forge": {"v": 3, "origin": "outside", "version": "1.0.0", "status": "ok",
    "manifest": {"id": "forge", "version": "1.0.0", "name": "Forge", "description": "d",
      "options": {"auth": {"type": "string", "enum": ["app", "token"], "default": "app", "description": "d"}},
      "ops": {"set_app": {"summary": "s"}, "set_token": {"summary": "s"}},
      "credentials": {
        "forge_token": {"supplied": true, "set_by": "set_token", "when": {"auth": "token"}},
        "forge_app_key": {"supplied": true, "set_by": "set_app", "when": {"auth": "app"}}}}}}}`), 0o644)
	if mode != "" || len(repos) > 0 {
		var cfg map[string]any
		if err := json.Unmarshal(w.good, &cfg); err != nil {
			w.t.Fatal(err)
		}
		if mode != "" {
			cfg["extensions"] = map[string]any{"forge": map[string]any{"auth": mode}}
		}
		var entries []any
		for _, slug := range repos {
			entries = append(entries, map[string]any{"slug": slug, "base": "main"})
		}
		if entries != nil {
			cfg["repos"] = entries
		}
		data, _ := json.Marshal(cfg)
		w.write(filepath.Join(w.root, "etc", "abox", "config.json"), data, 0o644)
	}
	for _, name := range sealed {
		w.write(filepath.Join(w.root, "etc", "credstore.encrypted", "abox-"+strings.ReplaceAll(name, "_", "-")+".cred"), []byte("sealed"), 0o600)
	}
}

// A box with no credential sealed for its host's mode adds the repository unchecked and says how to connect.
func TestReposAddOnABoxNotConnectedYetAddsItUnchecked(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	w.connected("", "forge_token") // the token is sealed, but the mode is app
	w.asked = func(slug string) { t.Errorf("the host was asked about %s", slug) }
	code, out, errOut := w.run("repos", "add", "acme/web", "--yes")
	want := "! acme/web was not checked with forge, because the box is not connected yet. Run sudo abox ext op forge set_app, then sudo abox doctor\n"
	if code != 0 || !strings.HasPrefix(out, want+applied+"added acme/web (base main)") || notRendered.ReplaceAllString(errOut, "") != "" {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	if code, out, _ := w.run("repos", "list"); code != 0 || !strings.Contains(out, "\nacme/web  ") {
		t.Errorf("repos list: %d %q", code, out)
	}
	// a sealed credential the host refuses still refuses the add
	w.connected("", "forge_app_key")
	w.asked = nil
	w.host.SlugErrors["o/denied"] = contracttest.FakeError{Kind: "auth", Error: "Forge refused the box's App key"}
	if code, _, errOut := w.run("repos", "add", "o/denied"); code == 0 || !strings.Contains(errOut, "the repo host refused o/denied (Forge refused the box's App key), so nothing was changed") {
		t.Errorf("refused: exit %d %q", code, errOut)
	}
}

// The repo host's title is its catalog name, else its id (no catalog here: forge).

// abox repos host: the mode, who the box acts as, the credential, and the host's access rows per repository.
func TestTheHostViewShowsTheConnectionAndEachRepository(t *testing.T) {
	w := newWorld(t)
	w.connectedWith("", []string{"acme/web", "acme/api"}, "forge_app_key")
	w.host.Health = contracttest.FakeHealth{Auth: "app", Login: "abox-test[bot]"}
	w.host.Checks = []contracttest.FakeCheck{
		{Name: "forge credential", Level: "ok", Text: "sealed; App accepted", About: "credential"},
		{Name: "forge access acme/web", Level: "ok", Text: "can push and open pull requests as abox-test[bot]", About: "access", Repo: "acme/web"},
		{Name: "forge access acme/api", Level: "fail", Text: "cannot push or open pull requests. Install the App on acme/api: https://forge.test/apps/abox-test/installations/new",
			About: "access", Repo: "acme/api"},
		{Name: "same account", Level: "ok", Text: "not a row of the view"},
	}
	code, out, errOut := w.reposHost()
	want := "forge: app mode, acting as abox-test[bot]\n" +
		"  ✓ forge_app_key  sealed\n" +
		"  ✓ acme/web       can push and open pull requests as abox-test[bot]\n" +
		"  ✗ acme/api       cannot push or open pull requests. Install the App on acme/api: https://forge.test/apps/abox-test/installations/new\n"
	if code != 0 || out != want {
		t.Fatalf("exit %d\n got %q\nwant %q\nerr %q", code, out, want, errOut)
	}
	code, out, _ = w.reposHost("--json")
	var got repoflow.HostStatus
	if code != 0 || json.Unmarshal([]byte(out), &got) != nil {
		t.Fatalf("--json: exit %d %q", code, out)
	}
	wantJSON := repoflow.HostStatus{Host: "forge", Title: "forge", Connected: true, Mode: "app", Login: "abox-test[bot]",
		Credential: &repoflow.HostCred{Name: "forge_app_key", State: "sealed"}, Setup: "sudo abox ext op forge set_app",
		Repos: []repoflow.HostRow{{Slug: "acme/web", Level: "ok", Text: "can push and open pull requests as abox-test[bot]"},
			{Slug: "acme/api", Level: "fail", Text: w.host.Checks[2].Text}}}
	if !reflect.DeepEqual(got, wantJSON) {
		t.Errorf("--json:\n got %+v\nwant %+v", got, wantJSON)
	}
	for _, key := range []string{`"host"`, `"title"`, `"connected"`, `"mode"`, `"login"`, `"credential"`, `"repos"`, `"setup"`} {
		if !strings.Contains(out, key) {
			t.Errorf("--json lacks %s: %s", key, out)
		}
	}
}

func TestTheHostViewInTokenModeAndNotConnected(t *testing.T) {
	w := newWorld(t)
	w.connected("token", "forge_token")
	w.host.Health = contracttest.FakeHealth{Auth: "token", Login: "octo"}
	w.host.Checks = []contracttest.FakeCheck{{Name: "forge credential", Level: "fail", Text: "sealed, but the token does not work", About: "credential"}}
	code, out, errOut := w.reposHost()
	if code != 0 || !strings.HasPrefix(out, "forge: token mode, acting as octo\n  ✗ forge_token  refused: sealed, but the token does not work\n") ||
		!strings.Contains(out, "No repository yet. Run sudo abox repos add OWNER/REPO.") {
		t.Fatalf("token: exit %d %q %q", code, out, errOut)
	}
	w = newWorld(t)
	w.connected("", "forge_token")
	code, out, errOut = w.reposHost()
	if code != 0 || out != "forge: not connected yet. Run sudo abox ext op forge set_app.\n" {
		t.Fatalf("not connected: exit %d %q %q", code, out, errOut)
	}
	if code, _, errOut := w.reposHost("bogus"); code != 2 || !strings.Contains(errOut, "repos host takes no arguments, got \"bogus\"") {
		t.Errorf("bogus: %d %q", code, errOut)
	}
}
