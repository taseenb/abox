package extcmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/extsetup/setupcli"
	"github.com/taseenb/abox/cli/internal/ui"
)

// `abox ext words --json`: the installed manifests' words, each verb's op and its declared args, and the setup.
func TestExtWordsListsTheInstalledWords(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.state = `{` + acmeInstalled(t) + `}`
	code, out, errOut := w.run(nil, "ext", "words", "--json")
	var l setupcli.Words
	if code != 0 || json.Unmarshal([]byte(out), &l) != nil || len(l.Words) != 1 {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	x := l.Words[0]
	if x.ID != "acme" || x.Word != "acme" || x.Default != "status" || !x.Setup || len(x.Verbs) != 3 ||
		x.Verbs["token"].Files["token"] != "token-file" || x.OpArgs["set_app"]["app_id"].Pattern == "" {
		t.Fatalf("%+v", x)
	}
	if code, out, _ := w.run(nil, "ext", "words"); code != 0 ||
		out != "acme  Connect the box to Acme (extension acme; verbs: app, setup, token)\n" {
		t.Fatalf("exit %d %q", code, out)
	}
	w.state = `{}`
	if code, out, _ := w.run(nil, "ext", "words"); code != 0 || out != "no installed extension adds a command\n" {
		t.Fatalf("none: exit %d %q", code, out)
	}
	// A record it cannot read is an error, never an empty list (a client runs the lookup as the person)
	w.state = `{` + acmeInstalled(t) + `}`
	unreadable := func(*clitest.Harness) {
		if err := os.Chmod(filepath.Join(w.root, "etc", "abox", "instance.json"), 0o000); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errOut = w.run(unreadable, "ext", "words", "--json")
	if code == 0 || strings.Contains(out, `"words"`) || !strings.Contains(errOut, "cannot read the box's record of its extensions (<ROOT>/etc/abox/instance.json)") {
		t.Fatalf("unreadable: exit %d %q %q", code, out, errOut)
	}
	if err := os.Chmod(filepath.Join(w.root, "etc", "abox", "instance.json"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// On the box as root, `abox acme ...` runs the installed extension's word: one lookup (ext words) as this abox's
// child, then the default read, an op with its fixed args and flags (a file's secret on stdin only), or the help.
func TestAWordRunsOnTheBox(t *testing.T) {
	t.Parallel()
	const token = "fake_acme_token_for_the_test"
	dir := t.TempDir()
	tokenFile, keyFile := filepath.Join(dir, "token"), filepath.Join(dir, "app.key")
	if os.WriteFile(tokenFile, []byte(token+"\n"), 0o600) != nil || os.WriteFile(keyFile, []byte("fake-key-body\n"), 0o600) != nil {
		t.Fatal("write")
	}
	w := newWorld(t)
	w.state = `{` + acmeInstalled(t) + `}`
	_, words, _ := w.run(nil, "ext", "words", "--json")
	asked := 0
	ask := func(_ context.Context, _ *cli.Env, _ string, fs ...ui.Field) error {
		asked++
		*fs[0].TextInput = "123456"
		return nil
	}
	onBox := func(h *clitest.Harness) {
		h.Env.IsRoot = func() bool { return true }
		h.Env.Executable = func() (string, error) { return boxAbox, nil }
		h.Env.Word = setupcli.RunWords(nil, ask)
		h.Runner.OnCmd(child("ext words")).Prints(words)
		h.Runner.OnCmd(child("ext op acme status")).Prints("Acme: token mode\n")
		h.Runner.OnCmd(child("ext op acme set_")).Prints(`{"op": "acme.set", "result": {"sealed": "x"}}` + "\n")
	}
	ran := func() []string {
		var out []string
		for _, c := range w.h.Runner.Recorded() {
			if strings.Contains(c.Cmd.Describe(), token) || strings.Contains(c.Cmd.Describe(), "fake-key-body") {
				t.Errorf("a secret is on a command line: %s", c.Cmd.Describe())
			}
			out = append(out, strings.Join(c.Cmd.Args, " ")+" <"+c.Stdin.Text())
		}
		return out
	}
	// alone: the default read
	if code, out, errOut := w.run(onBox, "acme"); code != 0 || out != "Acme: token mode\n" {
		t.Fatalf("acme: exit %d %q %q", code, out, errOut)
	}
	if got := ran(); len(got) != 2 || got[0] != "ext words --json <" || got[1] != "ext op acme status <" {
		t.Fatalf("acme: %q", got)
	}
	// a file's secret: read here, on stdin only, with the verb's fixed args
	if code, out, errOut := w.run(onBox, "acme", "token", "--token-file", tokenFile); code != 0 || strings.Contains(out+errOut, token) {
		t.Fatalf("token: exit %d %q %q", code, out, errOut)
	}
	if got := ran(); len(got) != 2 || got[1] != "ext op acme set_token use=true --secret token=- <"+token {
		t.Fatalf("token: %q", got)
	}
	// an arg's flag (app_id: --app-id) and a file; a missing arg asked in the form
	if code, _, errOut := w.run(onBox, "acme", "app", "--app-id=123456", "--key", keyFile); code != 0 || asked != 0 {
		t.Fatalf("app: exit %d %q, asked %d", code, errOut, asked)
	}
	if got := ran(); len(got) != 2 || got[1] != "ext op acme set_app app_id=123456 --secret key=- <fake-key-body" {
		t.Fatalf("app: %q", got)
	}
	if code, _, errOut := w.run(onBox, "acme", "app", "--key", keyFile); code != 0 || asked != 1 {
		t.Fatalf("app asked: exit %d %q, asked %d", code, errOut, asked)
	}
	// the help, from the same lookup
	for _, args := range [][]string{{"help", "acme"}, {"acme", "--help"}} {
		code, out, _ := w.run(onBox, args...)
		if code != 0 || !strings.Contains(out, "abox acme: Connect the box to Acme (extension acme)") ||
			!strings.Contains(out, "  app  Seal an App you have (--app-id APP_ID --key PATH)") ||
			!strings.Contains(out, "  token  Seal a token and use it (--token-file PATH)") ||
			!strings.Contains(out, "abox acme alone runs ext op acme status") {
			t.Fatalf("%v: exit %d %q", args, code, out)
		}
	}
	// refusals: a verb it has not, a flag it takes not, a word no extension declares (the box's words named)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"acme", "nope"}, "abox acme has no verb nope. Its verbs: app, setup, token"},
		{[]string{"acme", "token", "--token", "x"}, "abox acme token does not take --token"},
		{[]string{"acmee"}, "unknown command: acmee. The extensions on this box add acme, and abox help lists abox's own"},
	} {
		if code, _, errOut := w.run(onBox, c.args...); code != 2 || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: exit %d %q", c.args, code, errOut)
		}
	}
}
