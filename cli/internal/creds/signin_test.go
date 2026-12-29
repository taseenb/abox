package creds

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
)

// signInWorld: a box whose harness runs on its own sign-in, which the credentials step names.
func signInWorld(t *testing.T, h clitest.HarnessFixture, unit, config string) (*World, *clitest.Harness) {
	t.Helper()
	root := t.TempDir()
	clitest.ActiveHarness(t, root, h, unit)
	if config != "" {
		if err := os.WriteFile(filepath.Join(root, "etc", "abox", "config.json"), []byte(config), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hh := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	e := &hh.Env.Env
	p, err := e.BoxPaths(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	return newWorld(context.Background(), e, p), hh
}

func TestTheCredentialsStepSaysTheSignIn(t *testing.T) {
	w, h := signInWorld(t, clitest.ReleaseHarness("claude-code"), "abox-claude-code.service",
		`{"schema_version":4,"extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}}`+"\n")
	if err := w.acquireProviders(true); err != nil {
		t.Fatal(err)
	}
	out := h.Out.String()
	if strings.Contains(out, "provider anthropic has no key") || !strings.Contains(out, "own sign-in") {
		t.Errorf("the credentials step:\n%s", out)
	}
}

func TestProviderListNamesTheBoxsHarnesssCatalog(t *testing.T) {
	for _, c := range []struct {
		h          clitest.HarnessFixture
		unit, want string
	}{
		{clitest.ReleaseHarness("opencode"), "abox-opencode.service", "the OpenCode catalog names its variable"},
		{clitest.ReleaseHarness("claude-code"), "abox-claude-code.service", "the Claude catalog names its variable"},
	} {
		w, _ := signInWorld(t, c.h, c.unit, "")
		var out bytes.Buffer
		w.Providers().Human(&out, nil)
		if !strings.Contains(out.String(), c.want) || c.h != clitest.ReleaseHarness("opencode") && strings.Contains(out.String(), "OpenCode") {
			t.Errorf("%s: %s", c.h.ID, out.String())
		}
	}
}

// model set on a sign-in box asks for no key: sealing one would move the box to per-token billing.
func TestModelSetOnASignInAsksForNoKey(t *testing.T) {
	w, h := signInWorld(t, clitest.ReleaseHarness("claude-code"), "abox-claude-code.service",
		`{"schema_version":4,"admin_user":"tester","repos":[],"limits":{},"extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}},"providers":{"anthropic":{"env":["ANTHROPIC_API_KEY"]}}}`+"\n")
	home := t.TempDir()
	cfg, _ := os.ReadFile(w.p.ConfigDeployed)
	if err := os.MkdirAll(filepath.Join(home, ".abox"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".abox", "config.json"), cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	h.Runner.On("id").Responds(func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte("tester\n")} })
	h.Runner.On("getent").Responds(func(c sys.Cmd) sys.Result {
		if c.Args[0] == "passwd" {
			return sys.Result{Stdout: []byte("tester:x:1000:1000::" + home + ":/bin/sh\n")}
		}
		return sys.Result{ExitCode: 2}
	})
	err := w.SetModel("default", "anthropic/claude-opus-5-5", ModelRequest{NoTest: true})
	if len(h.Prompt.Questions) != 0 {
		t.Errorf("asked %q (err %v)\n%s%s", h.Prompt.Questions, err, h.Out.String(), h.Err.String())
	}
	if out := h.Out.String() + h.Err.String(); !strings.Contains(out, "sign-in") {
		t.Errorf("err %v, output:\n%s", err, out)
	}
}

// model show on a box whose harness runs on its sign-in says sign-in, never a missing key;
// no owners asked. The CLI's words: cmds/creds TestModelShowSaysTheSignIn.
func TestModelsSayTheSignIn(t *testing.T) {
	w, _ := signInWorld(t, clitest.ReleaseHarness("claude-code"), "abox-claude-code.service",
		`{"schema_version":4,"extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}}`+"\n")
	s, err := w.Models()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Models) != 1 || !s.Models[0].SignIn || s.Models[0].Sealed || s.Harness != "Claude" {
		t.Errorf("%+v (harness %q)", s.Models, s.Harness)
	}
}

// provider list on a sign-in box says sign-in for the harness's provider, never a missing key with provider login; no
// owners asked.
func TestProviderListSaysTheSignIn(t *testing.T) {
	w, _ := signInWorld(t, clitest.ReleaseHarness("claude-code"), "abox-claude-code.service",
		`{"schema_version":4,"extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}}`+"\n")
	l := w.Providers()
	if len(l.Providers) != 1 || l.Providers[0].ID != "anthropic" || !l.Providers[0].SignIn || l.Providers[0].Sealed {
		t.Fatalf("%+v", l.Providers)
	}
	var out bytes.Buffer
	l.Human(&out, nil)
	if said := out.String(); !strings.Contains(said, "anthropic              sign-in") || strings.Contains(said, "MISSING") || strings.Contains(said, "provider login") {
		t.Errorf("%s", said)
	}
}

// model show lists the roles in the picker's order, whatever the configuration's:
// default, small, builder, reviewer, triage, lead.
func TestModelsAreInThePickersOrder(t *testing.T) {
	w, _ := signInWorld(t, clitest.ReleaseHarness("opencode"), "abox-opencode.service", `{"schema_version":4,"extensions":{"opencode":{"models":`+
		`{"roles":{"builder":"x/b","reviewer":"x/r","triage":"x/t","lead":"x/l","extra":"x/x"},"small":"x/s","default":"x/d"}}}}`+"\n")
	s, err := w.Models()
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, m := range s.Models {
		kinds = append(kinds, m.Kind)
	}
	if got := strings.Join(kinds, ", "); got != "default, small, role triage, role lead, role builder, role reviewer, role extra" {
		t.Errorf("the order: %s", got)
	}
}

// provider logout leaves every subscription harness on its own sign-in, the default or not (no owners asked);
// another harness's models on the provider are its users, named by its id, and keep the key.
func TestLogoutLeavesEverySubscriptionHarnessOnItsSignIn(t *testing.T) {
	const opencode, claude = `"opencode":{"models":{"default":"deepseek/m"}}`, `"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}`
	for _, c := range []struct{ name, config, want string }{
		{"Claude beside", `{"schema_version":4,"harness":"opencode","extensions":{` + opencode + `,` + claude + `}}`, ""},
		{"Claude the default", `{"schema_version":4,"harness":"claude-code","extensions":{` + opencode + `,` + claude + `}}`, ""},
		{"OpenCode beside on the provider", `{"schema_version":4,"harness":"claude-code","extensions":{"opencode":{"models":{"default":"anthropic/m"}},` +
			`"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}}`, "still used by opencode's default model"},
	} {
		root := t.TempDir()
		clitest.TwoHarnesses(t, root, clitest.ReleaseHarness("opencode"), clitest.ReleaseHarness("claude-code"))
		if err := os.WriteFile(filepath.Join(root, "etc", "abox", "config.json"), []byte(c.config+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		hh := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
		e := &hh.Env.Env
		p, err := e.BoxPaths(context.Background(), false)
		if err != nil {
			t.Fatal(err)
		}
		w := newWorld(context.Background(), e, p)
		key := w.store.File("provider_anthropic")
		if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(key, []byte("sealed"), 0o600); err != nil {
			t.Fatal(err)
		}
		err = w.Logout("anthropic")
		_, kept := os.Stat(key)
		if c.want == "" && (err != nil || kept == nil) {
			t.Errorf("%s: %v (the key kept: %v)", c.name, err, kept == nil)
		}
		if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want) || kept != nil) {
			t.Errorf("%s: %v (the key kept: %v)", c.name, err, kept == nil)
		}
	}
}
