package extcmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

// GitHub's flows on the generic path: `abox ext setup github`, on GitHub's real manifest
// (extensions/github/extension.json). Its word's cases (`abox github app|token`) are in github_word_test.go.

// githubInstalled: GitHub's shipped manifest as installed.
func githubInstalled(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../../../extensions/github/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	return `"github": {"v": 3, "origin": "outside", "version": "1.0.0", "options_hash": "sha256:x", "status": "installed", "manifest": ` +
		string(data) + `}`
}

// githubWorld: an installed box with the github extension; view is its `abox ext ops github --json`.
func githubWorld(t *testing.T) (*world, string) {
	t.Helper()
	w := newWorld(t)
	w.state = `{` + githubInstalled(t) + `}`
	code, view, errOut := w.run(nil, "ext", "ops", "github", "--json")
	if code != 0 {
		t.Fatalf("ext ops github: exit %d %q", code, errOut)
	}
	return w, view
}

// onTheBox: this abox is the box's root; the box answers the view, the shows and the then-read as children of abox.
func onTheBox(root bool, view string, asked *[]string) func(h *clitest.Harness) {
	return func(h *clitest.Harness) {
		h.Env.IsRoot = func() bool { return root }
		h.Env.Executable = func() (string, error) { return boxAbox, nil }
		h.Runner.OnCmd(child("ext ops github")).Prints(view)
		h.Runner.OnCmd(child("ext op github token_help")).Prints(`{"op": "github.token_help", "result": {"lines": ["Make a classic token with the repo scope."],` +
			`"link": {"label": "Classic token", "url": "https://github.com/settings/tokens/new?scopes=repo&description=abox-box"}, "wait": "Press Enter once it is made"}}`)
		h.Runner.OnCmd(child("ext op github app_help")).Prints(`{"op": "github.app_help", "result": {"lines": ["Repository permissions: contents write, metadata read."]}}`)
		h.Runner.OnCmd(child("ext op github app_reach")).Prints(`{"op": "github.app_reach", "result": {"lines": ["The App reaches 2 repositories: acme/api, acme/web"]}}`)
		h.Runner.OnCmd(child("ext op github set_token")).Prints(`{"op": "github.set_token", "result": {"sealed": "github_token"}}` + "\n")
		h.Runner.OnCmd(child("ext op github set_app")).Prints(`{"op": "github.set_app", "result": {"sealed": "github_app_key"}}` + "\n")
		h.Runner.OnCmd(child("repos host")).Prints("GitHub: token mode, acting as octo\n  ✓ acme/web  can push and open pull requests as octo\n")
		// the setup's person: octo, on the box's people list already (asks nothing)
		h.Runner.OnCmd(child("ext op github whoami")).Prints(`{"op": "github.whoami", "result": {"source": "github", "id": "octo"}}`)
		h.Runner.OnCmd(child("people list")).Prints(`{"ok": true, "result": {"lists": [{"people": [{"name": "octo", "ids": ["github:octo"]}], "deployed": true}]}}`)
	}
}

// formAnswers: the forms' scripted answers in order, each form's title recorded; a form past the answers is a failure.
func formAnswers(t *testing.T, titles *[]string, answers ...func([]ui.Field)) {
	t.Helper()
	setupAsk = func(_ context.Context, _ *cli.Env, title string, fs ...ui.Field) error {
		*titles = append(*titles, title)
		if len(answers) == 0 {
			t.Fatalf("a form %q no answer was scripted for", title)
		}
		a := answers[0]
		answers = answers[1:]
		a(fs)
		return nil
	}
	t.Cleanup(func() { setupAsk = nil })
}

func choose(label string) func([]ui.Field) { return func(fs []ui.Field) { *fs[0].Radio = label } }
func goOn(fs []ui.Field)                   { *fs[0].Confirm = true }
func typed(text ...string) func([]ui.Field) {
	return func(fs []ui.Field) {
		for i, s := range text {
			*fs[i].TextInput = s
		}
	}
}

// ranOps: the ops and reads the box was asked, as children of abox, each as its words.
func ranOps(w *world) []string {
	var out []string
	for _, c := range w.h.Runner.Recorded() {
		if c.Cmd.Name == boxAbox && strings.HasPrefix(strings.Join(c.Cmd.Args, " "), "ext op github") || child("repos host")(c.Cmd) ||
			child("people")(c.Cmd) {
			out = append(out, strings.Join(c.Cmd.Args, " "))
		}
	}
	return out
}

// noSecretOutOfStdin: the secret reached no argument and no output, and no ssh ran.
func noSecretOutOfStdin(t *testing.T, w *world, out, errOut string, secrets ...string) {
	t.Helper()
	for _, c := range w.h.Runner.Recorded() {
		if c.Cmd.Name == "ssh" {
			t.Errorf("ssh ran on the box: %s", c.Cmd.Describe())
		}
		for _, s := range secrets {
			if strings.Contains(c.Cmd.Describe(), s) {
				t.Errorf("a secret is on a command line: %s", c.Cmd.Describe())
			}
		}
	}
	for _, s := range secrets {
		if strings.Contains(out+errOut, s) {
			t.Errorf("a secret was printed: %q %q", out, errOut)
		}
	}
}

// The token choice shows GitHub's token pages, asks the token masked (checked here), runs set_token with use=true and
// the token on standard input only, then reads repos host.
func TestGithubSetupSealsAToken(t *testing.T) {
	const token = "fake-gh-token-for-the-test"
	w, view := githubWorld(t)
	var titles []string
	formAnswers(t, &titles, choose("A token"), goOn, func(fs []ui.Field) {
		if len(fs) != 1 || !fs[0].Secret || fs[0].TextInput == nil || fs[0].Label != "token" {
			t.Fatalf("the token's field: %+v", fs)
		}
		for _, bad := range []string{"", "  ", strings.Repeat("x", 600)} { // an oversized one, none: refused here, before the op
			if err := fs[0].Check(bad); err == nil || strings.TrimSpace(bad) != "" && strings.Contains(err.Error(), strings.TrimSpace(bad)) {
				t.Errorf("%d bytes: %v", len(bad), err)
			}
		}
		if err := fs[0].Check(token); err != nil {
			t.Errorf("the token is refused: %v", err)
		}
		*fs[0].TextInput = token + "\n"
	}, func(fs []ui.Field) {
		if len(fs) != 1 || fs[0].Confirm == nil || !*fs[0].Confirm || fs[0].Label != "Add github:octo to the people list so they can use /abox?" {
			t.Fatalf("the person's question: %+v", fs)
		}
	})
	code, out, errOut := w.run(func(h *clitest.Harness) {
		h.Runner.OnCmd(child("people list")).Prints(`{"ok": true, "result": {"lists": [{"people": [], "deployed": true}]}}`)
		onTheBox(true, view, nil)(h)
	}, "ext", "setup", "github")
	if code != 0 {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	for _, s := range []string{"Connect the box to GitHub\n", "Make a classic token with the repo scope.\n",
		"  Classic token: https://github.com/settings/tokens/new?scopes=repo&description=abox-box\n",
		"GitHub: token mode, acting as octo\n  ✓ acme/web  can push and open pull requests as octo\n"} {
		if !strings.Contains(out, s) {
			t.Errorf("%q is missing from %q", s, out)
		}
	}
	if strings.Contains(out, "Delete its file") || strings.Contains(out, "rm ") {
		t.Errorf("a typed token names no file to delete: %q", out)
	}
	// the setup's person: octo is not on the list, so it is asked (yes), then added through people add
	want := []string{"ext op github token_help --json", "ext op github set_token use=true --secret token=-",
		"ext op github whoami --json", "people list --json", "people add octo github:octo --yes", "repos host"}
	if got := ranOps(w); !slices.Equal(got, want) {
		t.Errorf("ran %q, want %q", got, want)
	}
	if !slices.Equal(titles, []string{"How should the box sign in to GitHub?", "Press Enter once it is made", "github.set_token", "The people list"}) {
		t.Errorf("forms %q", titles)
	}
	sent := 0
	for _, c := range w.h.Runner.Recorded() {
		if child("ext op github set_token")(c.Cmd) {
			sent++
			if c.Stdin.Text() != token {
				t.Errorf("set_token: %d bytes on stdin", len(c.Stdin.Text()))
			}
		}
	}
	if sent != 1 {
		t.Errorf("set_token ran %d times", sent)
	}
	noSecretOutOfStdin(t, w, out, errOut, token)
}

// A token the op refuses prints the op's words and asks again (the step retries); no ends with the failure and seals
// nothing more; yes sends the new token, again on standard input.
func TestGithubSetupAsksAgainWhenTheOpRefusesTheToken(t *testing.T) {
	for _, again := range []bool{false, true} {
		w, view := githubWorld(t)
		var titles []string
		formAnswers(t, &titles, choose("A token"), goOn, typed("ghp_refused"),
			func(fs []ui.Field) { *fs[0].Confirm = again }, typed("ghp_second"))
		n := 0
		code, out, errOut := w.run(func(h *clitest.Harness) {
			h.Runner.OnCmd(child("ext op github set_token")).Responds(func(c sys.Cmd) sys.Result {
				if n++; n == 1 {
					return sys.Result{ExitCode: 1, Stderr: []byte("abox: GitHub refused the token\n")}
				}
				return sys.Result{Stdout: []byte(`{"sealed": "github_token"}`)}
			})
			onTheBox(true, view, nil)(h) // the first rule that matches answers
		}, "ext", "setup", "github")
		if !strings.Contains(errOut, "GitHub refused the token") || !strings.Contains(errOut, "github.set_token failed on this box") {
			t.Errorf("again %t: the refusal is not said: %q", again, errOut)
		}
		if (code == 0) != again || (n == 2) != again || slices.Contains(ranOps(w), "repos host") != again {
			t.Errorf("again %t: exit %d, set_token ran %d times, ran %q", again, code, n, ranOps(w))
		}
		if !slices.Contains(titles, "It did not work") {
			t.Errorf("again %t: the retry is not asked: %q", again, titles)
		}
		for _, c := range w.h.Runner.Recorded() {
			if child("ext op github set_token")(c.Cmd) && !strings.HasPrefix(c.Stdin.Text(), "ghp_") {
				t.Errorf("set_token: %q on stdin", c.Stdin.Text())
			}
		}
		noSecretOutOfStdin(t, w, out, errOut, "ghp_refused", "ghp_second")
	}
}

// An oversized token is refused in the form before any op runs; a user who is not root is refused before anything is
// read of the box beyond root's check; a token of two words, or of two lines, is refused in the form by set_token's
// pattern ("a token is one word on one line").
func TestGithubSetupRefusesBeforeTheOp(t *testing.T) {
	w, view := githubWorld(t)
	code, _, errOut := w.run(func(h *clitest.Harness) { // the rig's test mode lifts the root check: this box's is the real one
		onTheBox(false, view, nil)(h)
		getenv := h.Env.Getenv
		h.Env.Getenv = func(k string) string {
			if k == "ABOX_TEST" {
				return ""
			}
			return getenv(k)
		}
	}, "ext", "setup", "github")
	if code == 0 || !strings.Contains(errOut, "sudo abox ext setup") {
		t.Errorf("not root: exit %d %q", code, errOut)
	}
	for _, c := range w.h.Runner.Recorded() {
		t.Errorf("not root: ran %s", c.Cmd.Describe())
	}
	// two words, or two lines: refused in the form, the value not in the words
	w, view = githubWorld(t)
	var titles []string
	formAnswers(t, &titles, choose("A token"), goOn, func(fs []ui.Field) {
		for _, bad := range []string{"ghp_a ghp_b", "ghp_a\tghp_b", "ghp_a\nghp_b"} {
			if err := fs[0].Check(bad); err == nil || strings.Contains(err.Error(), "ghp_a") {
				t.Errorf("%q: %v", bad, err)
			}
		}
		*fs[0].TextInput = "ghp_a"
	})
	if code, out, errOut := w.run(onTheBox(true, view, nil), "ext", "setup", "github"); code != 0 {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
}

// The App you have shows where its ID and key are, asks the App ID (checked by its pattern) and the key file's path
// (read and checked here: missing and oversized refused), sets the App with the key on standard input only, says what
// the App reaches and names the key file as one quoted shell word, then reads repos host.
func TestGithubSetupSealsAnAppThePersonHas(t *testing.T) {
	const keyBody = "fake-pem-line-one\nfake-pem-line-two"
	dir := filepath.Join(t.TempDir(), "My Keys") // a folder with a space; a file name with a quote
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "it's.private-key.pem")
	big := filepath.Join(dir, "big.pem")
	if err := os.WriteFile(keyPath, []byte(keyBody+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(big, []byte(strings.Repeat("A", ext.OpArgMaxLen+100)), 0o600); err != nil {
		t.Fatal(err)
	}
	w, view := githubWorld(t)
	var titles []string
	formAnswers(t, &titles, choose("A GitHub App you have"), func(fs []ui.Field) {
		if len(fs) != 2 || fs[1].Secret || !strings.Contains(fs[1].Label, "a file on this machine") {
			t.Fatalf("the App's fields: %+v", fs)
		}
		for _, bad := range []string{"abc", "0123", "1234567890123"} {
			if fs[0].Check(bad) == nil {
				t.Errorf("the App ID %q passed", bad)
			}
		}
		if err := fs[1].Check(keyPath + ".gone"); err == nil || !strings.Contains(err.Error(), "cannot read ") {
			t.Errorf("a missing key file: %v", err)
		}
		if err := fs[1].Check(big); err == nil || !strings.Contains(err.Error(), "is longer than") {
			t.Errorf("an oversized key file: %v", err)
		}
		if err := fs[1].Check(keyPath); err != nil {
			t.Errorf("the key file is refused: %v", err)
		}
		*fs[0].TextInput, *fs[1].TextInput = "123456", keyPath
	})
	code, out, errOut := w.run(onTheBox(true, view, nil), "ext", "setup", "github")
	if code != 0 {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	rm := strings.NewReplacer("'", `'\''`).Replace(keyPath)
	for _, s := range []string{"Repository permissions: contents write, metadata read.\n", "The App reaches 2 repositories: acme/api, acme/web\n",
		"The key reached this box on standard input only. Delete its file from this machine: rm '" + rm + "'\n",
		"GitHub: token mode, acting as octo\n"} {
		if !strings.Contains(out, s) {
			t.Errorf("%q is missing from %q", s, out)
		}
	}
	want := []string{"ext op github app_help --json", "ext op github set_app app_id=123456 --secret key=-", "ext op github app_reach --json",
		"ext op github whoami --json", "people list --json", "repos host"}
	if got := ranOps(w); !slices.Equal(got, want) {
		t.Errorf("ran %q, want %q", got, want)
	}
	sent := 0
	for _, c := range w.h.Runner.Recorded() {
		if child("ext op github set_app")(c.Cmd) {
			sent++
			if c.Stdin.Text() != keyBody {
				t.Errorf("set_app: %d bytes on stdin", len(c.Stdin.Text()))
			}
		}
		if strings.Contains(c.Cmd.Describe(), keyPath) {
			t.Errorf("the key's path is on a command line: %s", c.Cmd.Describe())
		}
	}
	if sent != 1 {
		t.Errorf("set_app ran %d times", sent)
	}
	noSecretOutOfStdin(t, w, out, errOut, "fake-pem-line")
}

// A key the box refuses prints the op's words and asks again (GitHub's set_app step retries); no ends with the failure
// and reads nothing more; yes asks the App ID and the key file again and sends the key, again on standard input only.
func TestGithubSetupAsksAgainWhenTheBoxRefusesTheKey(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "app.pem")
	if err := os.WriteFile(keyPath, []byte("fake-pem\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, again := range []bool{false, true} {
		w, view := githubWorld(t)
		var titles []string
		formAnswers(t, &titles, choose("A GitHub App you have"), typed("123456", keyPath),
			func(fs []ui.Field) { *fs[0].Confirm = again }, typed("123456", keyPath))
		n := 0
		code, out, errOut := w.run(func(h *clitest.Harness) {
			h.Runner.OnCmd(child("ext op github set_app")).Responds(func(c sys.Cmd) sys.Result {
				if n++; n == 1 {
					return sys.Result{ExitCode: 1, Stderr: []byte("abox: GitHub refused the key\n")}
				}
				return sys.Result{Stdout: []byte(`{"sealed": "github_app_key"}`)}
			})
			onTheBox(true, view, nil)(h)
		}, "ext", "setup", "github")
		if !strings.Contains(errOut, "GitHub refused the key") || !strings.Contains(errOut, "github.set_app failed on this box") {
			t.Errorf("again %t: the refusal is not said: %q", again, errOut)
		}
		if !slices.Contains(titles, "It did not work") {
			t.Errorf("again %t: the retry is not asked: %q", again, titles)
		}
		got := ranOps(w)
		if (code == 0) != again || (n == 2) != again || slices.Contains(got, "repos host") != again ||
			slices.Contains(got, "ext op github app_reach --json") != again {
			t.Errorf("again %t: exit %d, set_app ran %d times, ran %q", again, code, n, got)
		}
		for _, c := range w.h.Runner.Recorded() {
			if child("ext op github set_app")(c.Cmd) && c.Stdin.Text() != "fake-pem" {
				t.Errorf("set_app: %d bytes on stdin", len(c.Stdin.Text()))
			}
		}
		noSecretOutOfStdin(t, w, out, errOut, "fake-pem")
	}
}

// The new App is the web UI's hand-off: its args asked here, then on the box itself the command that opens app_begin's
// form with them (sudo abox web --open PATH prints the tunnel and the login link); no op runs from the CLI, and no
// registration link is made here.
func TestGithubSetupsNewAppIsAHandoff(t *testing.T) {
	w, view := githubWorld(t)
	var titles []string
	formAnswers(t, &titles, choose("A new GitHub App (recommended)"), func(fs []ui.Field) {
		if len(fs) != 3 || fs[0].Label != "owner" || fs[1].Label != "org" || fs[2].Confirm == nil {
			t.Fatalf("the hand-off's form: %+v", fs)
		}
		if fs[0].Check("not an owner!") == nil {
			t.Error("owner is checked by its pattern")
		}
		*fs[0].TextInput, *fs[2].Confirm = "acme", true
	}, goOn)
	code, out, errOut := w.run(onTheBox(true, view, nil), "ext", "setup", "github")
	if code != 0 {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	want := "\n  sudo abox web --open '/config/extensions?op=github.app_begin&github.app_begin.owner=acme&github.app_begin.workflows=true'\n"
	if !strings.Contains(out, want) || strings.Contains(out, "apps/new") {
		t.Errorf("the hand-off names the web command and app_begin's form, no registration link: %q", out)
	}
	if !slices.Equal(titles, []string{"How should the box sign in to GitHub?", "github.app_begin", "Press Enter once it is done in the browser"}) {
		t.Errorf("forms %q", titles)
	}
	if got := ranOps(w); !slices.Equal(got, []string{"ext op github whoami --json", "people list --json", "repos host"}) {
		t.Errorf("a hand-off runs no op, then the person's reads and the read: %q", got)
	}
	for _, c := range w.h.Runner.Recorded() {
		if strings.Contains(strings.Join(c.Cmd.Args, " "), "app_begin") || strings.Contains(strings.Join(c.Cmd.Args, " "), "set_") {
			t.Errorf("ran %s", c.Cmd.Describe())
		}
	}
}

// The App's reach is the op app_reach's own lines: they are printed, its install link and its wait too; an op that does
// not answer is said with the command to run.
func TestGithubSetupSaysWhatTheAppReaches(t *testing.T) {
	for name, tc := range map[string]struct {
		answer string
		want   []string
		code   int
	}{
		"installed nowhere": {`{"op": "github.app_reach", "result": {"lines": ["! The App is installed nowhere yet."], "link": {"label": "Install it", "url": "https://github.com/apps/abox-box/installations/new"}, "wait": "Press Enter once it is installed"}}`,
			[]string{"! The App is installed nowhere yet.\n", "  Install it: https://github.com/apps/abox-box/installations/new\n"}, 0},
		"unreadable": {`not json`, []string{"abox: github.app_reach's answer is not a setup's lines"}, 1},
	} {
		keyPath := filepath.Join(t.TempDir(), "app.pem")
		if err := os.WriteFile(keyPath, []byte("fake-pem\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		w, view := githubWorld(t)
		var titles []string
		formAnswers(t, &titles, choose("A GitHub App you have"), typed("123456", keyPath), goOn, goOn)
		code, out, errOut := w.run(func(h *clitest.Harness) {
			h.Runner.OnCmd(child("ext op github app_reach")).Prints(tc.answer)
			onTheBox(true, view, nil)(h)
		}, "ext", "setup", "github")
		if code != tc.code {
			t.Errorf("%s: exit %d %q %q", name, code, out, errOut)
		}
		for _, s := range tc.want {
			if !strings.Contains(out+errOut, s) {
				t.Errorf("%s: %q is missing from %q %q", name, s, out, errOut)
			}
		}
		if tc.code == 0 && !slices.Contains(titles, "Press Enter once it is installed") {
			t.Errorf("%s: no wait for the install: %q", name, titles)
		}
	}
}

// With no terminal the setup is a usage error (exit 2) naming the command that lists the operations to script; it runs
// no op (the view is read to know the setup is declared).
func TestGithubSetupWantsATerminal(t *testing.T) {
	t.Parallel()
	w, view := githubWorld(t)
	code, _, errOut := w.run(onTheBox(true, view, nil), "ext", "setup", "github")
	if code != 2 || !strings.Contains(errOut, "asks its questions on a terminal") || !strings.Contains(errOut, "ext ops github") {
		t.Errorf("exit %d %q", code, errOut)
	}
	for _, o := range ranOps(w) {
		t.Errorf("ran %s", o)
	}
}
