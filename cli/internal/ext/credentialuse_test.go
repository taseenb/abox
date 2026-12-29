package ext

import (
	"strings"
	"testing"
)

func TestACredentialsSetByAndWhenAreChecked(t *testing.T) {
	cred := func(c map[string]any) func(m map[string]any) {
		return func(m map[string]any) { section(m, "credentials")["ext_test_secret"] = c }
	}
	cases := []struct {
		name string
		edit func(m map[string]any)
		want string
	}{
		{"set_by an undeclared op", cred(map[string]any{"supplied": true, "set_by": "set_key"}),
			`credentials.ext_test_secret.set_by "set_key" is not one of the extension's ops`},
		{"when an undeclared option", cred(map[string]any{"supplied": true, "when": map[string]any{"mode": "x"}}),
			`credentials.ext_test_secret.when: "mode" is not one of the extension's options`},
		{"when a value the option refuses", cred(map[string]any{"supplied": true, "when": map[string]any{"level": "mid"}}),
			`credentials.ext_test_secret.when.level: "mid" is not one of`},
		{"when a boolean option", cred(map[string]any{"supplied": true, "when": map[string]any{"verbose": "true"}}),
			`credentials.ext_test_secret.when: "verbose" is not a string option`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			problems := strings.Join(mutated(t, c.edit, nil), "\n")
			if !strings.Contains(problems, c.want) {
				t.Fatalf("want %q in:\n%s", c.want, problems)
			}
		})
	}
	ok := cred(map[string]any{"supplied": true, "when": map[string]any{"level": "high"}})
	if problems := mutated(t, ok, nil); problems != nil {
		t.Fatalf("a declared option's value refused: %v", problems)
	}
}

func TestTheGitHubCredentialsAreSetByTheirOps(t *testing.T) {
	cat, problems := Load(osReader(), "../../../extensions", "first-party")
	m := cat["github"]
	if m == nil {
		t.Fatalf("no github extension: %v", problems)
	}
	for name, want := range map[string]string{
		"github_app_key": "github_app_key is tested before it is sealed. Run sudo abox github app",
		"github_token":   "github_token is tested before it is sealed. Run sudo abox github token",
	} {
		if err := m.SetByRefusal(name); err == nil || err.Error() != want {
			t.Errorf("%s: refusal %v, want %q", name, err, want)
		}
	}
	if m.SealCommand("github_app_key") != "github app" || m.SealCommand("github_token") != "github token" {
		t.Errorf("seal commands %q, %q", m.SealCommand("github_app_key"), m.SealCommand("github_token"))
	}
	app, token := map[string]any{"auth": "app"}, map[string]any{"auth": "token"}
	for _, c := range []struct {
		name     string
		resolved map[string]any
		want     string
	}{
		{"github_app_key", app, ""}, {"github_app_key", token, "auth token"},
		{"github_token", token, ""}, {"github_token", app, "auth app"},
		{"github_token", map[string]any{}, "auth not set"},
	} {
		if got := m.NotUsed(c.name, c.resolved); got != c.want {
			t.Errorf("%s under %v: not used %q, want %q", c.name, c.resolved, got, c.want)
		}
	}
	other := &Manifest{ID: "other", Credentials: map[string]Credential{"other_key": {Supplied: true}}}
	if other.SetByRefusal("other_key") != nil || other.SealCommand("other_key") != "auth set other_key" ||
		other.NotUsed("other_key", nil) != "" {
		t.Error("a credential with no set_by or when is changed")
	}
	if other.OpCommand("set_key") != "ext op other set_key" || other.SetupCommand() != "" {
		t.Errorf("an op with no core command: %q, setup %q", other.OpCommand("set_key"), other.SetupCommand())
	}
}

// The commands read the declaration: the word's verb (setup: true, or the verb whose op it is), else ext setup ID or
// ext op ID OP.
func TestTheCommandsReadTheDeclaration(t *testing.T) {
	m := &Manifest{ID: "acme", Setup: &Setup{Title: "Connect Acme"}, Credentials: map[string]Credential{"acme_key": {SetBy: "set_key"}},
		Commands: &Commands{Word: "acme", Verbs: map[string]Verb{"key": {Op: "set_key"}, "setup": {Setup: true}}}}
	if m.SetupCommand() != "acme setup" || m.OpCommand("set_key") != "acme key" || m.SealCommand("acme_key") != "acme key" ||
		m.OpCommand("status") != "ext op acme status" {
		t.Errorf("declared: setup %q, set_key %q, seal %q, status %q", m.SetupCommand(), m.OpCommand("set_key"),
			m.SealCommand("acme_key"), m.OpCommand("status"))
	}
	m.Commands = nil
	if m.SetupCommand() != "ext setup acme" || m.OpCommand("set_key") != "ext op acme set_key" {
		t.Errorf("a setup with no word: %q, %q", m.SetupCommand(), m.OpCommand("set_key"))
	}
	// no core table: an extension with no word and no setup has the generic commands, whatever its id
	gh := &Manifest{ID: "github"}
	if gh.SetupCommand() != "" || gh.OpCommand("set_token") != "ext op github set_token" {
		t.Errorf("no table: %q, %q", gh.SetupCommand(), gh.OpCommand("set_token"))
	}
}
