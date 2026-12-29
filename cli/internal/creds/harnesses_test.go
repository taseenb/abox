package creds

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// twoWorld: a box with OpenCode (its catalog: deepseek and anthropic) and Claude (anthropic only), configured as
// config; the terminal answers no question unless given.
func twoWorld(t *testing.T, config string) (*World, *clitest.Harness) {
	t.Helper()
	root := t.TempDir()
	clitest.TwoHarnesses(t, root, clitest.ReleaseHarness("opencode"), clitest.ReleaseHarness("claude-code"))
	write := func(path, text string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "etc", "abox", "config.json"), config+"\n")
	repo, err := filepath.Abs(filepath.Join("..", "..", "..")) // the release's manifests, which a second harness needs
	if err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_SRC": repo})
	anthropic := `{"id":"anthropic","name":"Anthropic","key":{"env":["ANTHROPIC_API_KEY"]},"custom":false}`
	deepseek := `{"id":"deepseek","name":"DeepSeek","api":"openai","base_url":"https://deepseek.test/v1","key":{"env":["DEEPSEEK_API_KEY"]},"custom":false}`
	for id, providers := range map[string]string{"claude-code": anthropic, "opencode": deepseek + "," + anthropic} {
		write(filepath.Join(root, "opt", "abox", "extensions", id, "main.ts"), "export const catalog = 1\n")
		h.Runner.OnCmd(func(c sys.Cmd) bool {
			return slices.Contains(c.Args, "catalog") && strings.Contains(strings.Join(c.Args, " "), id)
		}).Prints(`{"result":{"providers":[` + providers + `],"models":[],"next":null}}` + "\n")
	}
	h.Runner.On("systemd-creds", "has-tpm2").Exits(1)
	h.Runner.On("systemd-creds", "encrypt").Responds(func(c sys.Cmd) sys.Result {
		_ = os.WriteFile(c.Args[len(c.Args)-1], []byte("sealed\n"), 0o600)
		return sys.Result{}
	})
	e := &h.Env.Env
	p, err := e.BoxPaths(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	return newWorld(context.Background(), e, p), h
}

const (
	claudeFirst = `{"schema_version":4,"harness":"claude-code","extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}},` +
		`"opencode":{"models":{"default":"deepseek/deepseek-flash"}}}}`
	openCodeFirst = `{"schema_version":4,"harness":"opencode","extensions":{"opencode":{"models":{"default":"deepseek/deepseek-flash"}},` +
		`"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}}`
	openCodeEmpty = `{"schema_version":4,"harness":"claude-code","extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}},"opencode":{}}}`
)

// provider login takes a provider that only the harness beside the default knows or uses, and its hint, when no model
// uses it, sets that harness's model, never the default's.
func TestProviderLoginLooksAtEveryHarness(t *testing.T) {
	for _, c := range []struct{ name, config, id, said, not string }{
		{"only the second knows it", claudeFirst, "deepseek", "The installer will use the key", "no model uses it"},
		{"only the second uses it", openCodeFirst, "anthropic", "The installer will use the key", "no model uses it"},
		{"none uses it", openCodeEmpty, "deepseek", "no model uses it yet. Run sudo abox model set --harness opencode default <provider/model>", "The installer will"},
	} {
		w, h := twoWorld(t, c.config)
		w.Values(sys.SecretValue("provider_"+c.id, secret.FromString("fake-key")))
		if err := w.Login(c.id, "", false); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if out := h.Out.String(); !strings.Contains(out, c.said) || strings.Contains(out, c.not) || !w.store.Has("provider_"+c.id) {
			t.Errorf("%s:\n%s", c.name, out)
		}
	}
	w, _ := twoWorld(t, claudeFirst)
	if err := w.Login("nope", "", false); err == nil || !strings.Contains(err.Error(), "unknown provider 'nope'") {
		t.Errorf("a provider no harness knows: %v", err)
	}
}

// provider list and a bare provider test name the second harness's provider, with its variable and its test's models.
func TestProviderListAndTestLookAtEveryHarness(t *testing.T) {
	w, h := twoWorld(t, claudeFirst)
	l := w.Providers()
	if len(l.Providers) != 2 || !l.Providers[0].SignIn {
		t.Fatalf("%+v", l.Providers)
	}
	if p := l.Providers[1]; p.ID != "deepseek" || p.SignIn || strings.Join(p.Users, "|") != "opencode's default model" ||
		strings.Join(p.EnvNames, " ") != "DEEPSEEK_API_KEY" {
		t.Errorf("%+v", p)
	}
	var out bytes.Buffer
	if l.Human(&out, nil); !strings.Contains(out.String(), "its harness's catalog names its variable") {
		t.Errorf("%s", out.String())
	}
	if args := strings.Join(w.probeArgs(nil, "deepseek", "provider_deepseek"), " "); args !=
		"llm --credential provider_deepseek --base-url https://deepseek.test/v1 --model deepseek-flash" {
		t.Errorf("the test: %s", args)
	}
	if ok, err := w.TestProviders(""); err != nil || !ok || !strings.Contains(h.Err.String(), "provider deepseek has no sealed key") {
		t.Errorf("%v %v: %s", ok, err, h.Err.String())
	}
}

// The installer asks the key of a harness beside the default once the configuration names its model; the default's was
// asked before, and a subscription's harness says its sign-in when no key is given.
func TestTheInstallerAsksTheKeysBesideTheDefault(t *testing.T) {
	for _, c := range []struct{ config, asked, said string }{
		{claudeFirst, "deepseek", "provider deepseek has no key yet"},
		{openCodeFirst, "anthropic", "provider anthropic needs no key"},
	} {
		w, h := twoWorld(t, c.config)
		h.Prompt.Answers = []string{""}
		if err := w.acquire(apply.AcquireOptions{Beside: w.p.ConfigDeployed}); err != nil {
			t.Fatal(err)
		}
		if q := h.Prompt.Questions; len(q) != 1 || !strings.Contains(q[0], "API key for provider "+c.asked+" ") || !strings.Contains(h.Out.String(), c.said) {
			t.Errorf("%s: asked %q\n%s%s", c.asked, q, h.Out.String(), h.Err.String())
		}
	}
}

// A provider the default runs on its own sign-in was not needed there: OpenCode beside it still asks for its key.
func TestTheInstallerAsksAKeyTheDefaultsSignInDidNotNeed(t *testing.T) {
	const claude, openCode = `"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}`, `"opencode":{"models":{"default":"anthropic/claude-sonnet-5-5"}}`
	for def, want := range map[string]int{"claude-code": 1, "opencode": 0} { // OpenCode's own round asked for it
		w, h := twoWorld(t, `{"schema_version":4,"harness":"`+def+`","extensions":{`+claude+`,`+openCode+`}}`)
		h.Prompt.Answers = []string{""}
		if err := w.acquire(apply.AcquireOptions{Beside: w.p.ConfigDeployed}); err != nil {
			t.Fatal(err)
		}
		if q := h.Prompt.Questions; len(q) != want || strings.Contains(h.Out.String(), "provider anthropic has no key yet") != (want == 1) {
			t.Errorf("%s the default: asked %q\n%s", def, q, h.Out.String())
		}
	}
}

// A key is tested on the models of the harness whose endpoint it goes to, in either order: Claude never calls the
// proxy of the admin's providers block. Another harness's models count at the same endpoint only.
func TestAKeyIsTestedOnTheModelsOfItsEndpoint(t *testing.T) {
	const proxy = `"providers":{"anthropic":{"settings":{"baseURL":"https://proxy.test/v1"},"env":["ANTHROPIC_API_KEY"]}},` +
		`"extensions":{"opencode":{"models":{"default":"anthropic/my-model"}},"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}}`
	const same = `"providers":{"acme":{"settings":{"baseURL":"https://acme.test/v1"},"env":["ACME_API_KEY"]}},` +
		`"extensions":{"opencode":{"models":{"default":"acme/one"}},"claude-code":{"models":{"default":"acme/two"}}}}`
	for _, c := range []struct{ def, rest, id, want string }{
		{"opencode", proxy, "anthropic", "--base-url https://proxy.test/v1 --model my-model"},
		{"claude-code", proxy, "anthropic", "--base-url https://proxy.test/v1 --model my-model"},
		{"opencode", same, "acme", "--base-url https://acme.test/v1 --model one --model two"},
	} {
		w, _ := twoWorld(t, `{"schema_version":4,"harness":"`+c.def+`",`+c.rest)
		if got := strings.Join(w.probeArgs(nil, c.id, "provider_"+c.id), " "); got != "llm --credential provider_"+c.id+" "+c.want {
			t.Errorf("%s the default: %s", c.def, got)
		}
	}
}

// A provider is on a sign-in only when all that uses it is: one harness or extension that needs the key makes it missing.
func TestAProviderIsOnASignInOnlyForAll(t *testing.T) {
	const bothAnthropic = `{"schema_version":4,"harness":"opencode","extensions":{"opencode":{"models":{"default":"anthropic/m"}},` +
		`"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}}`
	memory := []apply.ModelUse{{Name: "Memory", Choice: box.ModelChoice{Provider: "anthropic"}}}
	for _, c := range []struct {
		name, config string
		uses         []apply.ModelUse
		signIn       bool
	}{
		{"Claude alone", claudeFirst, nil, true},
		{"OpenCode before Claude", bothAnthropic, nil, false},
		{"an extension beside Claude", claudeFirst, memory, false},
	} {
		w, _ := twoWorld(t, c.config)
		if users, signIn := w.usersOf("anthropic", c.uses); signIn != c.signIn {
			t.Errorf("%s: sign-in %v, users %q", c.name, signIn, users)
		}
	}
}
