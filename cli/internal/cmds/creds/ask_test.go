package creds

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/sys"
)

// onTerminal: the run's standard input and error are a terminal's, typed keys (one program's: a test's keys are read at
// once, so each case draws one choice or one form).
func (w *world2) onTerminal(keys string) {
	w.h.Env.InTTY, w.h.Env.ErrTTY, w.h.Env.In = true, true, strings.NewReader(keys)
}

var escape = regexp.MustCompile(`\x1b\[[0-9;?<>=$]*[a-zA-Z~]`)

// screen: what a terminal shows of drawn text, its escapes gone.
func screen(drawn string) string { return escape.ReplaceAllString(drawn, "") }

// keyed: a box whose default model runs on provider acme (a custom one: abox cannot test its API), its key sealed when
// sealed.
func keyed(t *testing.T, sealed bool) *world2 {
	t.Helper()
	w := newBox(t)
	w.withState()
	cfg := `{"schema_version": 4, "providers": {"acme": {"env": ["ACME_API_KEY"], "models": {"m1": {}}}},
	  "extensions": {"opencode": {"models": {"default": "acme/m1"}}}}` + "\n"
	w.write("etc/abox/config.json", cfg)
	if sealed {
		cred := w.cred(box.CredentialFile("provider_acme"))
		if err := os.MkdirAll(filepath.Dir(cred), 0o700); err != nil {
			t.Fatal(err)
		}
		w.write(filepath.Join("etc", "credstore.encrypted", box.CredentialFile("provider_acme")), "sealed\n")
	}
	return w
}

// sealedWith: the value that reached systemd-creds on its standard input ("" none).
func (w *world2) sealedWith() string {
	for _, r := range w.h.Runner.Recorded() {
		if strings.HasPrefix(r.Cmd.Describe(), "systemd-creds encrypt") {
			return r.Stdin.Text()
		}
	}
	return ""
}

// A verb not given its provider on a terminal offers the providers provider list shows; the choice goes on as the word.
func TestAProviderVerbAsksForTheProvider(t *testing.T) {
	t.Run("login: every provider listed, the key from the file", func(t *testing.T) {
		w := keyed(t, false)
		w.onTerminal("\r")
		code, out, errOut := w.run("provider", "login", "--secret-file", w.write("k.env", "provider_acme="+fixtureKey+"\n"), "--no-test")
		if code != 0 || !strings.Contains(screen(errOut), "Which provider?  acme") || !strings.Contains(out, "✓ acme's key sealed, not tested\n") ||
			w.sealedWith() != fixtureKey {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
		w.swept(out, errOut)
	})
	t.Run("logout: the keys sealed", func(t *testing.T) {
		w := keyed(t, true)
		w.write("etc/abox/config.json", `{"schema_version": 4, "providers": {"acme": {"env": ["ACME_API_KEY"]}}}`+"\n")
		w.onTerminal("\r")
		code, out, errOut := w.run("provider", "logout")
		if code != 0 || !strings.Contains(screen(errOut), "Which provider?  acme") || out != "✓ acme's key removed (provider_acme)\n" {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
	t.Run("test: every provider first", func(t *testing.T) {
		w := keyed(t, true)
		w.onTerminal("\r")
		code, out, errOut := w.run("provider", "test")
		if code != 0 || !strings.Contains(screen(errOut), "Which provider?  every provider") ||
			out != "! acme's key is sealed. abox cannot test its API, so the key is first checked when a model runs\n" {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
}

// On a terminal the key is a masked line of a form: never shown, sealed from systemd-creds' standard input.
func TestTheKeyIsAMaskedLine(t *testing.T) {
	w := keyed(t, false)
	w.onTerminal(fixtureKey + "\r")
	code, out, errOut := w.run("provider", "login", "acme", "--no-test")
	drawn := screen(errOut)
	if code != 0 || !strings.Contains(drawn, "acme's API key") || !strings.Contains(drawn, "Key  hidden") || w.sealedWith() != fixtureKey {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if strings.Contains(out+errOut, fixtureKey) {
		t.Errorf("the key was shown: %q", drawn)
	}
	w.swept(out, errOut)
	// Esc leaves it: nothing sealed, exit 130
	w = keyed(t, false)
	w.onTerminal("\x1b")
	if code, out, errOut := w.run("provider", "login", "acme", "--no-test"); code != 130 || out != "" || w.sealedWith() != "" {
		t.Errorf("Esc: exit %d: %q %q", code, out, errOut)
	}
}

// auth set and auth test ask for the credential and the extension.
func TestAnAuthVerbAsksForTheCredential(t *testing.T) {
	t.Run("set: the credentials the extensions declare", func(t *testing.T) {
		w := newBox(t)
		write := w.hello()
		secrets := filepath.Join(w.root, "s.env")
		write(secrets, "hello_db=pw-one\n")
		w.onTerminal("\r")
		code, out, errOut := w.run("auth", "set", "--secret-file", secrets)
		if code != 0 || !strings.Contains(screen(errOut), "Which credential?  hello_db") || w.sealedWith() != "pw-one" ||
			out != "✓ hello_db sealed (extension hello's)\n! the services are not installed yet. The installer will use the credential\n" {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
	t.Run("set NAME: the value a masked line", func(t *testing.T) {
		w := newBox(t)
		w.hello()
		w.onTerminal("pw-two\r")
		code, out, errOut := w.run("auth", "set", "hello_db")
		if code != 0 || !strings.Contains(screen(errOut), "hello_db  hidden") || w.sealedWith() != "pw-two" || strings.Contains(out+errOut, "pw-two") {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
	t.Run("test: every extension first", func(t *testing.T) {
		w := newBox(t)
		w.write("etc/abox/instance.json", `{"schema": "abox/instance@1", "schema_version": 1,
  "extensions": {"hello": {"v": 3, "origin": "outside", "version": "1.0.0", "status": "installed",
    "manifest": {"id": "hello", "version": "1.0.0", "name": "Hello", "description": "d",
      "ops": {"test": {"summary": "Test hello", "run": ["/bin/true"]}}}}}}`)
		w.onTerminal("\r")
		code, out, errOut := w.run("auth", "test")
		if code != 1 || !strings.Contains(screen(errOut), "Which extension?  every extension") || !strings.HasPrefix(out, "✗ hello: ") ||
			strings.Count(out, "\n") != 1 {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
}

// Without a terminal a verb missing its word keeps its usage error; a test verb tests every one.
func TestWithoutATerminalTheVerbsKeepTheirUsage(t *testing.T) {
	w := keyed(t, true)
	for args, want := range map[string]string{
		"provider login":  "abox: provider login needs one provider",
		"provider logout": "abox: provider logout needs one provider. Run sudo abox provider list to see them",
		"auth set":        "abox: auth set needs a NAME",
	} {
		if code, _, errOut := w.run(strings.Fields(args)...); code != 2 || !strings.Contains(errOut, want) || strings.Contains(errOut, "Which") {
			t.Errorf("%s: %d %q", args, code, errOut)
		}
	}
	if code, out, errOut := w.run("provider", "test"); code != 0 || out != "! acme's key is sealed. abox cannot test its API, so the key is first checked when a model runs\n" ||
		strings.Contains(errOut, "Which") {
		t.Errorf("provider test: %d %q %q", code, out, errOut)
	}
}

// The verbs are quiet: no long line without -v, the details with it, and under "Details:" when the command fails.
func TestTheProviderVerbsAreQuiet(t *testing.T) {
	w := keyed(t, false)
	// the services are installed: the key's apply runs, and fails (this box has no admin configuration)
	unit := filepath.Join(w.root, "etc", "systemd", "system", "abox-agentd.service")
	if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
		t.Fatal(err)
	}
	w.write(filepath.Join("etc", "systemd", "system", "abox-agentd.service"), "[Unit]\n")
	file := w.write("k.env", "provider_acme="+fixtureKey+"\n")
	code, out, errOut := w.run("provider", "login", "acme", "--secret-file", file, "--no-test")
	if code != 0 || strings.Contains(out, "   ") || out != "✓ acme's key sealed, not tested\n✗ The configuration was not applied\n" {
		t.Fatalf("quiet: exit %d: %q %q", code, out, errOut)
	}
	if !strings.Contains(errOut, "Details:\n") || !strings.Contains(errOut, "   sealed provider_acme (not tested)\n") {
		t.Errorf("a failed step prints the details: %q", errOut)
	}
	w = keyed(t, false)
	file = w.write("k.env", "provider_acme="+fixtureKey+"\n")
	code, out, errOut = w.run("-v", "provider", "login", "acme", "--secret-file", file, "--no-test")
	if code != 0 || !strings.Contains(out, "   --no-test: the key is stored without a test\n") || strings.Contains(errOut, "Details:") {
		t.Fatalf("-v: exit %d: %q %q", code, out, errOut)
	}
	w.swept(out, errOut)
}

// auth test's line per extension: why it failed, from its answer's parts; -v adds the whole answer.
func TestAuthTestSaysEachExtensionInALine(t *testing.T) {
	res := &ops.ExtTested{Results: map[string]ops.ExtTestRow{
		"alpha":  {OK: true, Result: []byte(`{"login":"bot"}`)},
		"forge2": {OK: true, Result: []byte(`{"ok":true,"app":{"ok":true,"status":"not used"},"token":{"ok":true,"kind":"classic","warning":"the classic token has scopes abox does not need: admin:org."}}`)},
		"beta":   {Result: []byte(`{"ok":false,"token":{"ok":false,"error":"no answer"},"app":{"ok":false,"error":"not sealed"}}`)},
		"gamma":  {Error: "gamma declares no op named test"},
		"delta":  {Result: []byte(`{"ok":false}`)},
		"forge":  {NotConnected: "sudo abox forge setup"},
	}}
	var b strings.Builder
	AuthTested{ExtTested: res}.Human(&b, nil)
	want := "✓ alpha: its credentials work\n✗ beta: app: not sealed; token: no answer\n✗ delta: its test failed. Run it again with -v to see its answer\n" +
		"! forge: not connected yet. Run sudo abox forge setup\n✓ forge2: its credentials work (token: classic)\n" +
		"! forge2: the classic token has scopes abox does not need: admin:org.\n✗ gamma: gamma declares no op named test\n"
	if b.String() != want {
		t.Errorf("got\n%s", b.String())
	}
	b.Reset()
	AuthTested{ExtTested: &ops.ExtTested{Results: map[string]ops.ExtTestRow{"alpha": res.Results["alpha"]}}, verbose: true}.Human(&b, nil)
	if b.String() != "✓ alpha: its credentials work\n    {\n      \"login\": \"bot\"\n    }\n" {
		t.Errorf("-v: %q", b.String())
	}
}

// With no model of the provider chosen, a provider that lists its models without a key tests nothing: login seals the key
// and says so, and never that the key works.
func TestALoginThatNoModelTestedSaysNotTested(t *testing.T) {
	w := newBox(t)
	w.withState()
	w.write("etc/abox/config.json", `{"schema_version": 4, "providers": {"acme": {"settings": {"baseURL": "https://acme.test/v1"}, "env": ["ACME_API_KEY"]}},
	  "extensions": {"opencode": {}}}`+"\n")
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "systemd-run" && slices.Contains(c.Args, "llm") }).Prints(box.KeyInDoubt + "\n")
	code, out, errOut := w.run("provider", "login", "acme", "--secret-file", w.write("k.env", "provider_acme="+fixtureKey+"\n"))
	if code != 0 || !strings.Contains(out, "✓ acme's key sealed, not tested\n") || strings.Contains(out, "works") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	w.swept(out, errOut)
}
