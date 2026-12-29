package extcmd

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

const boxAbox = "/usr/local/bin/abox"

// acmeInstalled: the extsetup fixture's manifest (a setup of three choices) as installed.
func acmeInstalled(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../extsetup/testdata/acme/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	return `"acme": {"v": 3, "origin": "outside", "version": "1.0.0", "options_hash": "sha256:x", "status": "installed", "manifest": ` +
		string(data) + `}`
}

// child: this abox run as a child on the box with words starting with verb.
func child(verb string) func(sys.Cmd) bool {
	return func(c sys.Cmd) bool { return c.Name == boxAbox && strings.HasPrefix(strings.Join(c.Args, " "), verb) }
}

// The view a client's setup reads: each op's declared args (pattern, max_len, secret), the word and the setup.
func TestExtOpsJSONCarriesTheSetupAndTheArgs(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.state = `{` + acmeInstalled(t) + `}`
	code, out, errOut := w.run(nil, "ext", "ops", "acme", "--json")
	var v struct {
		Setup *struct {
			Choices []struct {
				Label string `json:"label"`
			} `json:"choices"`
		} `json:"setup"`
		Commands *struct {
			Word string `json:"word"`
		} `json:"commands"`
		Ops []struct {
			Name     string `json:"name"`
			ArgSpecs map[string]struct {
				Type    string `json:"type"`
				Pattern string `json:"pattern"`
				MaxLen  int    `json:"max_len"`
			} `json:"arg_specs"`
		} `json:"ops"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &v) != nil || v.Setup == nil || len(v.Setup.Choices) != 3 || v.Commands == nil ||
		v.Commands.Word != "acme" {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	for _, o := range v.Ops {
		if o.Name == "acme.set_token" {
			if a := o.ArgSpecs["token"]; a.Type != "secret" || a.MaxLen != 64 || a.Pattern == "" {
				t.Errorf("set_token's token: %+v", a)
			}
			return
		}
	}
	t.Errorf("no acme.set_token in %q", out)
}

// `sudo abox ext setup acme` on the box: the view read as a child, the token choice's help, the token asked here and
// sent to set_token on its standard input only, then the setup's read.
func TestExtSetupOnTheBoxRunsTheDeclaredSetup(t *testing.T) {
	const token = "fake_acme_token_for_the_test"
	w := newWorld(t)
	w.state = `{` + acmeInstalled(t) + `}`
	_, view, _ := w.run(nil, "ext", "ops", "acme", "--json")
	answers := []func([]ui.Field){
		func(fs []ui.Field) { *fs[0].Radio = "A token" },
		func(fs []ui.Field) { *fs[0].Confirm = true }, // the help's wait
		func(fs []ui.Field) { *fs[0].TextInput = token }}
	setupAsk = func(_ context.Context, _ *cli.Env, _ string, fs ...ui.Field) error {
		a := answers[0]
		answers = answers[1:]
		a(fs)
		return nil
	}
	t.Cleanup(func() { setupAsk = nil })
	code, out, errOut := w.run(func(h *clitest.Harness) {
		h.Env.IsRoot = func() bool { return true }
		h.Env.Executable = func() (string, error) { return boxAbox, nil }
		h.Runner.OnCmd(child("ext ops acme")).Prints(view)
		h.Runner.OnCmd(child("ext op acme token_help")).Prints(`{"op": "acme.token_help", "result": {"lines": ["Make a token on Acme."], "wait": "Press Enter once it is made"}}`)
		h.Runner.OnCmd(child("ext op acme set_token")).Prints(`{"op": "acme.set_token", "result": {"sealed": "acme_token"}}` + "\n")
		h.Runner.OnCmd(child("ext op acme status")).Prints("Acme: token mode\n")
	}, "ext", "setup", "acme")
	if code != 0 || !strings.Contains(out, "Make a token on Acme.\n") || !strings.HasSuffix(out, "Acme: token mode\n") {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	sent := 0
	for _, c := range w.h.Runner.Recorded() {
		if strings.Contains(c.Cmd.Describe(), token) {
			t.Errorf("the token is on a command line: %s", c.Cmd.Describe())
		}
		if child("ext op acme set_token")(c.Cmd) {
			sent++
			if words := strings.Join(c.Cmd.Args, " "); words != "ext op acme set_token use=true --secret token=-" || c.Stdin.Text() != token {
				t.Errorf("set_token: %q with %d bytes on stdin", words, len(c.Stdin.Text()))
			}
		}
	}
	if sent != 1 || strings.Contains(out+errOut, token) || len(answers) != 0 {
		t.Errorf("set_token ran %d times, %d answers left, or the token was printed", sent, len(answers))
	}
}

// An extension that declares no setup is refused with the one command to run instead: its ext ops.
func TestExtSetupRefusesAnExtensionWithNoSetup(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	code, _, errOut := w.run(func(h *clitest.Harness) {
		h.Env.IsRoot = func() bool { return true }
		h.Env.Executable = func() (string, error) { return boxAbox, nil }
		h.Runner.OnCmd(child("ext ops plain")).Prints(`{"id": "plain", "ops": []}`)
	}, "ext", "setup", "plain")
	if code == 0 || !strings.Contains(errOut, "extension plain has no guided setup. Run sudo abox ext ops plain to see its operations") {
		t.Errorf("exit %d %q", code, errOut)
	}
	if code, _, errOut := w.run(nil, "ext", "setup"); code != 2 || !strings.Contains(errOut, "ext setup takes one extension's id") {
		t.Errorf("no id: %d %q", code, errOut)
	}
}
