package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extsetup/setupcli"
)

// `abox github …` is the github extension's declared word (extensions/github/extension.json's commands),
// run from a client through the one lookup. These are the ports of deploy's githubapp and githubtoken cases that drove
// the core's own commands (C1's rows 11, 14, 18 and 19): the same flags, the secret read here and sent on stdin only.

// githubWords: the box's answer to `abox ext words --json` with GitHub's shipped manifest installed.
func githubWords(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../../extensions/github/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := ext.Parse(data, "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(setupcli.Words{Words: []setupcli.Word{setupcli.WordOf(m)}})
	if err != nil {
		t.Fatal(err)
	}
	return string(out) + "\n"
}

// githubWorld: the client's world, the box prod (not the default) with GitHub's word, its ops sealing what they get.
func githubWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.h.Env.DefaultBox = func() (string, error) { return "", nil }
	w.h.Runner.OnCmd(sshWith("ext words")).Prints(githubWords(t))
	w.h.Runner.OnCmd(sshWith("ext op github set_token")).Prints(`{"op": "github.set_token", "result": {"sealed": "github_token"}}` + "\n")
	w.h.Runner.OnCmd(sshWith("ext op github set_app")).Prints(`{"op": "github.set_app", "result": {"sealed": "github_app_key"}}` + "\n")
	w.h.Runner.OnCmd(sshWith("repos host")).Prints("GitHub: token mode, acting as octo\n")
	return w
}

// ranOnBox: the abox verbs the box ran, each its words after `sh` (the sudo wrapper's) or after `abox` (a verb run as
// the person, the word lookup), once (a root verb's sudo check runs the same words first).
func ranOnBox(w *world) []string {
	var out []string
	for _, c := range w.h.Runner.Recorded() {
		if c.Cmd.Name == "ssh" {
			line := c.Cmd.Args[len(c.Cmd.Args)-1]
			if i := strings.LastIndex(line, " sh "); i >= 0 {
				line = line[i+4:]
			} else {
				line = strings.TrimPrefix(line, "abox ")
			}
			if len(out) == 0 || out[len(out)-1] != line {
				out = append(out, line)
			}
		}
	}
	return out
}

func writeFile(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// abox github token --token-file: one lookup, then set_token with use=true as root, the token on its standard input
// only, and the file named for deletion (the shell suites' "Delete its file from this machine: rm PATH").
func TestGithubTokenIsGitHubsWord(t *testing.T) {
	const token = "fake-gh-token-for-the-test"
	path := writeFile(t, "token.txt", token+"\n")
	w := githubWorld(t)
	if code := w.run("-b", "prod", "github", "token", "--token-file", path); code != 0 {
		t.Fatalf("exit %d %q", code, w.h.Err.String())
	}
	if got := strings.Join(ranOnBox(w), "|"); got != "ext words --json|ext op github set_token use=true --secret token=-" {
		t.Fatalf("ran %q", got)
	}
	last := w.h.Runner.Recorded()[len(w.h.Runner.Recorded())-1]
	if last.Stdin.Text() != token || !strings.Contains(last.Cmd.Args[len(last.Cmd.Args)-1], "sudo -n") {
		t.Errorf("set_token: %d bytes on stdin, %s", len(last.Stdin.Text()), last.Cmd.Describe())
	}
	if !strings.Contains(w.h.Out.String(), "The token reached prod on standard input only. Delete its file from this machine: rm "+path+"\n") {
		t.Errorf("the rm line: %q", w.h.Out.String())
	}
	if strings.Contains(strings.Join(w.h.Runner.Calls(), "\n")+w.h.Out.String()+w.h.Err.String(), token) {
		t.Errorf("the token is on a command line or printed")
	}
}

// A missing file, an oversized one, an empty one and one whose token is not one word (set_token's pattern) are refused
// here, before any op (only the lookup reached the box); no terminal and no --token-file names the flag.
func TestGithubTokenRefusesABadFileBeforeTheOp(t *testing.T) {
	two := writeFile(t, "two", "fake-gh one-more-word\n")
	for name, c := range map[string]struct{ path, want string }{
		"missing":   {filepath.Join(t.TempDir(), "gone"), "cannot read "},
		"oversized": {writeFile(t, "big", strings.Repeat("x", 600)), "is longer than 512 bytes"},
		"empty":     {writeFile(t, "empty", "\n"), "it is empty"},
		"two words": {two, "the token in " + two + ": it does not match"},
	} {
		w := githubWorld(t)
		if code := w.run("-b", "prod", "github", "token", "--token-file", c.path); code == 0 || !strings.Contains(w.h.Err.String(), c.want) {
			t.Errorf("%s: exit %d %q", name, code, w.h.Err.String())
		}
		if got := ranOnBox(w); len(got) != 1 {
			t.Errorf("%s: ran %q", name, got)
		}
	}
	w := githubWorld(t)
	if code := w.run("-b", "prod", "github", "token"); code != 2 ||
		!strings.Contains(w.h.Err.String(), "abox github token needs token, asked on a terminal. Without one, give its flags: abox help github") {
		t.Errorf("no terminal: exit %d %q", code, w.h.Err.String())
	}
}

// abox github app --app-id ID --key PATH without a terminal: set_app with the App ID as an argument and the key on
// stdin only; a flag alone, or an App ID its pattern refuses, is refused before the op.
func TestGithubAppIsGitHubsWord(t *testing.T) {
	const key = "fake-pem-line-one\nfake-pem-line-two"
	path := writeFile(t, "app.pem", key+"\n")
	w := githubWorld(t)
	if code := w.run("-b", "prod", "github", "app", "--app-id", "123456", "--key", path); code != 0 {
		t.Fatalf("exit %d %q", code, w.h.Err.String())
	}
	if got := strings.Join(ranOnBox(w), "|"); got != "ext words --json|ext op github set_app app_id=123456 --secret key=-" {
		t.Fatalf("ran %q", got)
	}
	last := w.h.Runner.Recorded()[len(w.h.Runner.Recorded())-1]
	if last.Stdin.Text() != key || strings.Contains(strings.Join(w.h.Runner.Calls(), "\n")+w.h.Out.String(), "fake-pem") {
		t.Errorf("set_app: %d bytes on stdin, or the key is on a command line or printed", len(last.Stdin.Text()))
	}
	if !strings.Contains(w.h.Out.String(), "Delete its file from this machine: rm "+path+"\n") {
		t.Errorf("the rm line: %q", w.h.Out.String())
	}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"the App ID alone": {[]string{"--app-id", "123456"}, "abox github app needs key, asked on a terminal"},
		"the key alone":    {[]string{"--key", path}, "abox github app needs app_id, asked on a terminal"},
		"a name, no ID":    {[]string{"--app-id", "acme-abox", "--key", path}, "does not match"},
		"a flag it lacks":  {[]string{"--token-file", path}, "abox github app does not take --token-file. Run abox help github"},
	} {
		w := githubWorld(t)
		if code := w.run(append([]string{"-b", "prod", "github", "app"}, c.args...)...); code == 0 || !strings.Contains(w.h.Err.String(), c.want) {
			t.Errorf("%s: exit %d %q", name, code, w.h.Err.String())
		}
		if got := ranOnBox(w); len(got) != 1 {
			t.Errorf("%s: ran %q", name, got)
		}
	}
}

// abox github alone runs repos host (its default read, as root), --json passed on; its help names the verbs and the
// flags today's commands had.
func TestGithubAloneShowsTheHostView(t *testing.T) {
	w := githubWorld(t)
	if code := w.run("-b", "prod", "github"); code != 0 || w.h.Out.String() != "GitHub: token mode, acting as octo\n" {
		t.Fatalf("exit %d %q %q", code, w.h.Out.String(), w.h.Err.String())
	}
	if code := w.run("-b", "prod", "github", "--json"); code != 0 {
		t.Fatalf("--json: exit %d %q", code, w.h.Err.String())
	}
	if got := strings.Join(ranOnBox(w), "|"); got != "ext words --json|repos host|ext words --json|repos host --json" {
		t.Errorf("ran %q", got)
	}
	if code := w.run("-b", "prod", "help", "github"); code != 0 {
		t.Fatalf("help: exit %d %q", code, w.h.Err.String())
	}
	for _, s := range []string{"abox github: show the box's GitHub connection and repository access (extension github)",
		"abox github alone runs repos host",
		"  app  test an App's key, seal it and switch to it (--app-id APP_ID --key PATH)",
		"  setup  connect the box to GitHub (asks for an App or a token)",
		"  token  test a token, seal it and switch to it (--token-file PATH)"} {
		if !strings.Contains(w.h.Out.String(), s) {
			t.Errorf("%q is missing from %q", s, w.h.Out.String())
		}
	}
}

// The lookup reads the box's record as the person, never under sudo, so a locked box
// with no terminal is asked no password for it (the word's verb, as root, says what sudo needs); a box that does not
// answer the lookup is not called an unknown command.
func TestTheWordLookupRunsAsThePerson(t *testing.T) {
	w := githubWorld(t)
	if code := w.run("-b", "prod", "github", "token", "--token-file", writeFile(t, "token.txt", "fake-gh-token\n")); code != 0 {
		t.Fatalf("exit %d %q", code, w.h.Err.String())
	}
	looked := false
	for _, c := range w.h.Runner.Recorded() {
		if line := strings.Join(c.Cmd.Args, " "); c.Cmd.Name == "ssh" && strings.Contains(line, "ext words") {
			looked = true
			if strings.Contains(line, "sudo") {
				t.Errorf("the lookup runs under sudo: %s", c.Cmd.Describe())
			}
		}
	}
	if !looked {
		t.Fatal("no lookup ran")
	}
	w = newWorld(t)
	w.h.Runner.OnCmd(sshWith("ext words")).Exits(255).Complains("ssh: connect to host box.example.com port 22: Connection refused\n")
	if code := w.run("-b", "prod", "github"); code == 0 || strings.Contains(w.h.Err.String(), "unknown command") ||
		!strings.Contains(w.h.Err.String(), "github is not one of abox's own commands, and prod did not answer which commands its extensions add") {
		t.Fatalf("unreachable: exit %d %q", code, w.h.Err.String())
	}
}
