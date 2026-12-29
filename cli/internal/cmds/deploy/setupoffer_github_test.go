package deploy

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extsetup"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// GitHub's install-time setup on the generic path, on GitHub's real manifest.

func githubManifest(t *testing.T) *ext.Manifest {
	t.Helper()
	data, err := os.ReadFile("../../../../extensions/github/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := ext.Parse(data, "")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// githubOffer: the install's offer for GitHub's declared setup on the registered box my-box, its forms answered by
// answers; the box answers its view as its `abox ext ops github --json` gives it (each op's declared args). The
// returned ran lists the words of each op or read the box was asked, and fails the test when a secret is in an argument.
func githubOffer(t *testing.T, secrets []string, answers ...string) (out interface{ String() string }, s *scripted, ran func() []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hangBound)
	t.Cleanup(cancel)
	m := githubManifest(t)
	view := extsetup.View{ID: "github", Name: m.Name, Setup: m.Setup}
	for _, name := range m.OpNames() {
		view.Ops = append(view.Ops, extsetup.Op{Name: ext.OpName("github", name), Specs: m.Ops[name].Args})
	}
	viewJSON, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	short, err := os.MkdirTemp("/tmp", "abo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": t.TempDir(), "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "ABOX_SSH_MUX": "0"})
	h.Env.In, h.Env.InTTY, h.Env.ErrTTY, h.Env.TermOut, h.Env.TermErr = strings.NewReader(""), true, true, &h.Out, &h.Err
	on := func(words string) func(sys.Cmd) bool {
		return func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(c.Args[len(c.Args)-1], words) }
	}
	h.Runner.OnCmd(on("ext ops github")).Prints(string(viewJSON))
	h.Runner.OnCmd(on("ext op github token_help")).Prints(`{"op":"github.token_help","result":{"lines":["Make a classic token with the repo scope."],` +
		`"link":{"label":"Classic token","url":"https://github.com/settings/tokens/new?scopes=repo&description=abox-my-box"},"wait":"Press Enter once it is made"}}`)
	h.Runner.OnCmd(on("ext op github app_help")).Prints(`{"op":"github.app_help","result":{"lines":["Repository permissions: contents write, metadata read."]}}`)
	h.Runner.OnCmd(on("ext op github app_reach")).Prints(`{"op":"github.app_reach","result":{"lines":["The App reaches 2 repositories: acme/api, acme/web"]}}`)
	h.Runner.OnCmd(on("ext op github set_token")).Prints(`{"op":"github.set_token","result":{"sealed":"github_token"}}` + "\n")
	h.Runner.OnCmd(on("ext op github set_app")).Prints(`{"op":"github.set_app","result":{"sealed":"github_app_key"}}` + "\n")
	h.Runner.OnCmd(on("repos host")).Prints("GitHub: token mode, acting as octo\n")
	// the setup's person: octo, on the box's people list already (asks nothing)
	h.Runner.OnCmd(on("ext op github whoami")).Prints(`{"op":"github.whoami","result":{"source":"github","id":"octo"}}`)
	h.Runner.OnCmd(on("people list")).Prints(`{"ok":true,"result":{"lists":[{"people":[{"name":"octo","ids":["github:octo"]}],"deployed":true}]}}`)
	s = &scripted{t: t, answers: answers}
	d := &deploy{client: remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv)), ask: s.ask}
	q, done := h.Env.Quiet()
	d.offerDeclared(ctx, q, remote.Box{Name: "my-box", Dest: "admin@my-box.example"}, m)
	_ = done(nil)
	return &h.Out, s, func() []string {
		var words []string
		for _, c := range h.Runner.Recorded() {
			last := c.Cmd.Args[len(c.Cmd.Args)-1]
			for _, secret := range secrets {
				if strings.Contains(c.Cmd.Describe(), secret) {
					t.Errorf("a secret is in an argument: %s", last)
				}
			}
			i := strings.LastIndex(last, "' sh ")
			if !strings.Contains(last, "exec sudo -n abox") || i < 0 {
				continue // the sudo check before a run
			}
			verb := last[i+len("' sh "):]
			if strings.Contains(verb, "set_token") && (verb != "ext op github set_token use=true --secret token=-" || c.Stdin.Text() != fakeToken) {
				t.Errorf("set_token: %s with %d bytes on stdin", verb, len(c.Stdin.Text()))
			}
			words = append(words, verb)
		}
		return words
	}
}

// The question is the manifest's own words and comes first; no (or a cancel) names the setup command for later and asks
// the box nothing; yes walks the setup.
func TestTheInstallOffersToConnectGitHubThroughItsSetup(t *testing.T) {
	m := githubManifest(t)
	if m.Setup == nil || m.Setup.Question != "Connect the box to GitHub now?" {
		t.Fatalf("GitHub's setup question: %+v", m.Setup)
	}
	later := "Run abox -b my-box " + m.SetupCommand() + " later.\n"
	for _, answers := range [][]string{{"n"}, {}} {
		out, s, ran := githubOffer(t, nil, answers...)
		s.asked(t, m.Setup.Question)
		if !strings.Contains(out.String(), later) || len(ran()) != 0 {
			t.Errorf("%q: out %q, ran %q", answers, out.String(), ran())
		}
	}
	out, s, ran := githubOffer(t, []string{fakeToken}, "y", "A token", "y", fakeToken)
	s.asked(t, m.Setup.Question, m.Setup.Choose, "Go on", "token")
	if strings.Contains(out.String(), "later") || !strings.Contains(out.String(), "GitHub: token mode") {
		t.Errorf("yes: out %q", out.String())
	}
	_ = ran
}

// GitHub's token pages (the classic page with the repo scope), the token asked masked and sent on set_token's standard
// input only with use=true, then the box's view; no key file is named.
func TestTheInstallSealsAGitHubToken(t *testing.T) {
	out, s, ran := githubOffer(t, []string{fakeToken}, "y", "A token", "y", fakeToken)
	s.asked(t, "Connect the box to GitHub now?", "How should the box sign in to GitHub?", "Go on", "token")
	for _, w := range []string{"https://github.com/settings/tokens/new?scopes=repo&description=abox-my-box", "GitHub: token mode, acting as octo"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("%q is missing from %q", w, out.String())
		}
	}
	want := []string{"ext ops github --json", "ext op github token_help --json", "ext op github set_token use=true --secret token=-",
		"ext op github whoami --json", "people list --json", "repos host"}
	if got := ran(); !slices.Equal(got, want) {
		t.Errorf("ran %q, want %q", got, want)
	}
	if strings.Contains(out.String(), "Delete its file") || strings.Contains(out.String(), "rm ") || strings.Contains(out.String(), fakeToken) {
		t.Errorf("the token's output: %q", out.String())
	}
}

// An App you have: GitHub's pointer, the App ID and the key file asked (the key read on this machine, sent on set_app's
// standard input only), what the App reaches, and the key file named as one quoted shell word (a folder with a space, a
// file name with a quote).
func TestTheInstallSealsAGitHubAppThePersonHas(t *testing.T) {
	const key = "fake-pem-line-one\nfake-pem-line-two"
	// HOME is /home/t in the harness: the key's path is absolute, on this machine
	dir := filepath.Join(t.TempDir(), "My Keys")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "it's.private-key.pem")
	if err := os.WriteFile(keyPath, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, s, ran := githubOffer(t, []string{"fake-pem-line", keyPath}, "y", "A GitHub App you have", "123456", keyPath)
	s.asked(t, "Connect the box to GitHub now?", "How should the box sign in to GitHub?", "app_id", "key (a file on this machine)")
	rm := strings.NewReplacer("'", `'\''`).Replace(keyPath)
	for _, w := range []string{"Repository permissions: contents write, metadata read.\n", "The App reaches 2 repositories: acme/api, acme/web\n",
		"Delete its file from this machine: rm '" + rm + "'\n", "GitHub: token mode, acting as octo"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("%q is missing from %q", w, out.String())
		}
	}
	want := []string{"ext ops github --json", "ext op github app_help --json", "ext op github set_app app_id=123456 --secret key=-", "ext op github app_reach --json",
		"ext op github whoami --json", "people list --json", "repos host"}
	if got := ran(); !slices.Equal(got, want) {
		t.Errorf("ran %q, want %q", got, want)
	}
	if strings.Contains(out.String(), "fake-pem-line") || strings.Contains(out.String(), "Install the App") {
		t.Errorf("out %q", out.String())
	}
}

// The new App is the web UI's hand-off: its args asked here, then this abox's child abox -b my-box web --detach --open
// PATH opens app_begin's form with them in the browser; the flow waits for Enter, then reads the view. No op runs from
// the CLI; the registration link is the box's app_begin's.
func TestTheInstallsNewGitHubAppIsAHandoff(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), hangBound)
	defer cancel()
	m := githubManifest(t)
	view := extsetup.View{ID: "github", Name: m.Name, Setup: m.Setup}
	for _, name := range m.OpNames() {
		view.Ops = append(view.Ops, extsetup.Op{Name: ext.OpName("github", name), Specs: m.Ops[name].Args})
	}
	viewJSON, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	short, err := os.MkdirTemp("/tmp", "abo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	const self = "/usr/local/bin/abox"
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": t.TempDir(), "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "ABOX_SSH_MUX": "0"})
	h.Env.In, h.Env.InTTY, h.Env.ErrTTY, h.Env.TermOut, h.Env.TermErr = strings.NewReader(""), true, true, &h.Out, &h.Err
	h.Env.Executable = func() (string, error) { return self, nil }
	on := func(words string) func(sys.Cmd) bool {
		return func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(c.Args[len(c.Args)-1], words) }
	}
	h.Runner.OnCmd(on("ext ops github")).Prints(string(viewJSON))
	h.Runner.OnCmd(on("repos host")).Prints("GitHub: app mode\n")
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == self }).Prints("the tunnel to my-box is open in the background\n")
	// the setup's person: the box answers no whoami here, so the login is asked; empty skips
	s := &scripted{t: t, answers: []string{"y", "A new GitHub App (recommended)", "acme", "", "y", "y", ""}}
	d := &deploy{client: remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv)), ask: s.ask}
	q, done := h.Env.Quiet()
	d.offerDeclared(ctx, q, remote.Box{Name: "my-box", Dest: "admin@my-box.example"}, m)
	_ = done(nil)
	s.asked(t, "Connect the box to GitHub now?", "How should the box sign in to GitHub?", "owner", "org", "workflows", "Go on",
		"What is your GitHub login, to add you to the people list?")
	var web [][]string
	for _, c := range h.Runner.Recorded() {
		if c.Cmd.Name == self {
			web = append(web, c.Cmd.Args)
		} else if last := c.Cmd.Args[len(c.Cmd.Args)-1]; strings.Contains(last, "app_begin") || strings.Contains(last, "set_") ||
			strings.Contains(last, "people add") {
			t.Errorf("ran %s", c.Cmd.Describe())
		}
	}
	want := []string{"-b", "my-box", "web", "--detach", "--open",
		"/config/extensions?op=github.app_begin&github.app_begin.owner=acme&github.app_begin.workflows=true"}
	if len(web) != 1 || !slices.Equal(web[0], want) {
		t.Errorf("the web's child: %q, want %q", web, want)
	}
	if out := h.Out.String(); !strings.Contains(out, "The form is open in the box's web UI") ||
		!strings.Contains(out, "GitHub: app mode") || strings.Contains(out, "apps/new") || strings.Contains(out, "later") {
		t.Errorf("out %q, err %q", out, h.Err.String())
	}
}

// The install's offer is for GitHub when no flag chose: an --option of github or the
// credential it declares chose already, and another extension's option does not (the install's own wiring is
// TestTheInstallAsksADeclaredSetupOnlyWhenNoFlagChose's, here on GitHub's manifest).
func TestTheInstallOffersGitHubsSetupOnlyWhenNoFlagChose(t *testing.T) {
	data, err := os.ReadFile("../../../../extensions/github/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "./extensions/github/extension.json", Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil || gz.Close() != nil {
		t.Fatal(err)
	}
	tree := remote.Tree{Data: buf.Bytes()}
	for _, tc := range []struct {
		name string
		r    installRequest
		want int
	}{
		{"no flag", installRequest{}, 1},
		{"another extension's option", installRequest{options: pairList{"docker.x=1"}}, 1},
		{"auth=token", installRequest{options: pairList{"github.auth=token"}}, 0},
		{"its credential", installRequest{credentials: pairList{"github_token=/root/t"}}, 0},
	} {
		if got := declaredSetups(&tc.r, tree); len(got) != tc.want {
			t.Errorf("%s: %d setups, want %d", tc.name, len(got), tc.want)
		}
	}
}
