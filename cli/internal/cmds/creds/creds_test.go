package creds

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	core "github.com/taseenb/abox/cli/internal/creds"
	"github.com/taseenb/abox/cli/internal/sys"
)

// These pin what a replay cannot: Ctrl-C and Ctrl-D at the prompt, a secret only on systemd-creds' stdin.

type world2 struct {
	t    *testing.T
	root string
	h    *clitest.Harness
	reg  *cli.Registry
}

func newBox(t *testing.T) *world2 {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	clitest.WithHarness(t, root, "opencode")
	w := &world2{t: t, root: root}
	w.h = clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	w.reg = cli.NewRegistry()
	Register(w.reg)
	r := w.h.Runner
	r.On("systemd-creds", "has-tpm2").Exits(1)
	r.On("systemd-creds", "encrypt").Responds(func(c sys.Cmd) sys.Result {
		_ = os.WriteFile(c.Args[len(c.Args)-1], []byte("sealed\n"), 0o600)
		return sys.Result{}
	})
	return w
}

func (w *world2) cred(name string) string {
	return filepath.Join(w.root, "etc", "credstore.encrypted", name)
}

// installer: the installer's credential operations on this box; call runs one with a scripted prompter with no answers.
func (w *world2) installer() core.Installer { return core.Installer{Env: &w.h.Env.Env} }

func (w *world2) call() apply.CredCall {
	s := w.h.Env.Session
	getenv := s.Getenv
	prompts := filepath.Join(w.root, "no-prompts")
	s.Getenv = func(k string) string {
		if k == "ABOX_TEST_PROMPTS" {
			return prompts
		}
		return getenv(k)
	}
	return apply.CredCall{Ctx: context.Background(), S: s, Exe: "/opt/abox/bin/abox"}
}

func (w *world2) run(args ...string) (int, string, string) {
	w.h.Out.Reset()
	w.h.Err.Reset()
	code := w.h.Run(w.reg, args...)
	return code, w.h.Out.String(), w.h.Err.String()
}

// hello installs extension hello, whose credential is hello_db; it answers its file writer.
func (w *world2) hello() func(path, text string) {
	write := func(path, text string) {
		w.t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			w.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			w.t.Fatal(err)
		}
	}
	write(filepath.Join(w.root, "etc", "abox", "instance.json"), `{"schema": "abox/instance@1", "schema_version": 1,
  "extensions": {"hello": {"v": 3, "origin": "outside", "version": "1.0.0", "status": "failed",
    "manifest": {"id": "hello", "version": "1.0.0", "name": "Hello", "description": "d", "data": {"dirs": ["/var/lib/hello"]},
      "credentials": {"hello_db": {"generate": "hex32", "unless_data": "/var/lib/hello/db", "keep_with_data": true}}}}}}`)
	write(filepath.Join(w.root, "etc", "abox", "config.json"), `{"schema_version": 4}`)
	return write
}

func TestTheHiddenPromptsKeys(t *testing.T) {
	w := newBox(t)
	w.hello()
	w.h.Prompt.Fail = sys.ErrInterrupted
	if code, out, errOut := w.run("auth", "set", "hello_db"); code != 130 || out != "" || strings.Contains(errOut, "abox: no ") {
		t.Errorf("Ctrl-C: %d %q %q", code, out, errOut)
	}
	w.h.Prompt.Fail = sys.ErrNoInput
	if code, _, errOut := w.run("auth", "set", "hello_db"); code != 1 || !strings.HasSuffix(errOut, "abox: no hello_db was given. Pass one with --secret-file PATH\n") {
		t.Errorf("Ctrl-D: %d %q", code, errOut)
	}
	if _, err := os.Stat(w.cred("abox-hello-db.cred")); err == nil {
		t.Error("a value was sealed")
	}
	for _, c := range w.h.Runner.Calls() {
		if strings.HasPrefix(c, "systemd-creds encrypt") {
			t.Errorf("nothing was to be sealed: %s", c)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	w := newBox(t)
	for args, want := range map[string]string{
		"auth set GitHub":                   "abox: auth set needs a NAME, the credential of an installed extension. For a model's key, run sudo abox provider login PROVIDER",
		"auth set":                          "abox: auth set needs a NAME, the credential of an installed extension",
		"auth test a b":                     "abox: auth test takes at most one extension's id",
		"auth test Bad_Id":                  "abox: auth test takes an extension's id",
		"model set deepseek/x":              "abox: model set needs default, small or abox and a model",
		"provider login":                    "abox: provider login needs one provider",
		"provider login a b":                "abox: provider login takes one provider",
		"model set small a/b c/d":           "abox: model set takes one model",
		"model set --role boss x/y":         "abox: --role is one of triage, lead, builder, reviewer",
		"model set default --role lead x/y": "abox: model set takes default, small, abox or --role ROLE, not two of them",
		"model list extra":                  "abox: model list takes no arguments",
	} {
		if code, _, errOut := w.run(strings.Fields(args)...); code != 2 || !strings.Contains(errOut, want) {
			t.Errorf("%s: %d %q", args, code, errOut)
		}
	}
}

// An extension's credential is sealed by name, its value only on systemd-creds' stdin; undeclared names seal nothing.
func TestAnExtensionsCredentialIsSetByItsName(t *testing.T) {
	w := newBox(t)
	write := w.hello()
	secrets := filepath.Join(w.root, "s.env")
	for _, c := range []struct{ value, said string }{{"pw-one", "hello_db sealed (extension hello's)"}, {"pw-two", "hello_db replaced (extension hello's)"}} {
		write(secrets, "hello_db="+c.value+"\n")
		code, out, errOut := w.run("auth", "set", "hello_db", "--secret-file", secrets)
		if code != 0 || !strings.Contains(out, c.said) || !strings.Contains(out, "The installer will use the credential") {
			t.Fatalf("%s: %d %q %q", c.value, code, out, errOut)
		}
		if _, err := os.Stat(w.cred("abox-hello-db.cred")); err != nil {
			t.Fatal(err)
		}
		sealed := false
		for _, r := range w.h.Runner.Recorded() {
			if strings.Contains(r.Cmd.Describe()+strings.Join(r.Cmd.Env, " "), c.value) {
				t.Errorf("the value is on a command line or in an environment: %s", r.Cmd.Describe())
			}
			sealed = sealed || strings.HasPrefix(r.Cmd.Describe(), "systemd-creds encrypt") && r.Stdin.Text() == c.value
		}
		if !sealed {
			t.Errorf("%s did not reach systemd-creds on its standard input", c.value)
		}
	}
	if code, _, errOut := w.run("auth", "set", "other_key", "--secret-file", secrets); code != 1 ||
		!strings.Contains(errOut, "abox: other_key is not a credential of an installed extension") {
		t.Errorf("another name: %d %q", code, errOut)
	}
	if _, err := os.Stat(w.cred("abox-other-key.cred")); err == nil {
		t.Error("a credential no extension declares was sealed")
	}
}
