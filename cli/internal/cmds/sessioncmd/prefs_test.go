package sessioncmd

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// sshWorld: a client with the box "prod" reached over the fake runner's ssh; git answers user.name and user.email.
// prefs holds each line session.prefs read on its standard input; refuse is how many opens the box refuses for want
// of an identity.
type sshWorld struct {
	h      *clitest.Harness
	home   string
	reg    *cli.Registry
	prefs  []string
	opens  int
	refuse int
}

func newSSHWorld(t *testing.T, missing ...string) *sshWorld {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	w := &sshWorld{home: t.TempDir()}
	w.h = clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": w.home, "USER": "t"})
	boxes, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err == nil {
		err = boxes.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, nil)
	}
	if err == nil { // a second box, not the default: its hints name it (abox -b lab)
		err = boxes.Add(remote.Box{Name: "lab", Dest: "admin@lab.example.com"}, nil)
	}
	if err == nil {
		err = boxes.Save()
	}
	if err != nil {
		t.Fatal(err)
	}
	rc := remote.NewClient(remote.NewResolver(w.h.Env.FS, w.h.Env.Getenv))
	client.Install(w.h.Env, rc)
	w.reg = cli.NewRegistry()
	w.reg.Add(cli.Simple(cli.Spec{Path: cli.AliasPath, Summary: "a", Where: cli.OnBox, Remote: cli.RemoteInteractive, Hidden: true}, nil))
	Register(w.reg, rc)
	w.h.Env.InTTY = true
	for key, value := range map[string]string{"user.name": "Ada Lovelace\n", "user.email": "ada@example.com\n"} {
		if slices.Contains(missing, key) {
			w.h.Runner.On("git", "config", "--get", key).Fails(sys.ErrNotFound)
		} else {
			w.h.Runner.On("git", "config", "--get", key).Prints(value)
		}
	}
	w.h.Runner.On("ssh").Responds(func(c sys.Cmd) sys.Result {
		line := strings.Join(c.Args, " ")
		switch {
		case strings.Contains(line, "session.prefs") && c.Stdin != nil: // not sudo's probe
			b, _ := io.ReadAll(c.Stdin)
			w.prefs = append(w.prefs, string(b))
			return sys.Result{Stdout: []byte(`{"ok":true,"result":{"set":["user.name","user.email"]}}` + "\n")}
		case strings.Contains(line, " -t -- ") && strings.Contains(line, "session open"): // the session, on a terminal
			w.opens++
			if w.refuse > 0 {
				w.refuse--
				return sys.Result{ExitCode: NoIdentityCode}
			}
		}
		return sys.Result{}
	})
	return w
}

func (w *sshWorld) tui(t *testing.T, body string) {
	dir := filepath.Join(w.h.Env.Getenv("XDG_CONFIG_HOME"), "opencode")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tui.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (w *sshWorld) run(t *testing.T, args ...string) {
	t.Helper()
	if code := w.h.Run(w.reg, append([]string{"-b", "prod"}, args...)...); code != 0 {
		t.Fatalf("%v: %d %s", args, code, w.h.Err.String())
	}
}

// noSecretsInArgv: no command this client ran carries the identity or the tui.json (ssh's argv, the box's sudo argv
// inside it).
func (w *sshWorld) noSecretsInArgv(t *testing.T, tui string) {
	t.Helper()
	for _, call := range w.h.Runner.Recorded() {
		argv := strings.Join(append([]string{call.Cmd.Name}, call.Cmd.Args...), " ")
		for _, v := range []string{"Ada Lovelace", "ada@example.com", "git-name", "git-email", "tui-json", tui,
			base64.StdEncoding.EncodeToString([]byte(tui))} {
			if v != "" && strings.Contains(argv, v) {
				t.Errorf("%q is on a command line: %s", v, argv)
			}
		}
	}
}

// The prefs go once on standard input, not again while unchanged, again after a change; never on a command line.
func TestTheClientSendsItsPrefsApartOnlyWhenTheyChange(t *testing.T) {
	w := newSSHWorld(t)
	tui := `{"theme":"tokyonight"}`
	w.tui(t, tui)
	w.run(t, "opencode", "acme/web", "-c")
	if len(w.prefs) != 1 || w.opens != 1 {
		t.Fatalf("prefs %q, opens %d", w.prefs, w.opens)
	}
	var sent ops.SessionPrefsArgs
	if err := json.Unmarshal([]byte(w.prefs[0]), &sent); err != nil || sent.GitName != "Ada Lovelace" || sent.GitEmail != "ada@example.com" ||
		sent.Files[".config/opencode/tui.json"] != base64.StdEncoding.EncodeToString([]byte(tui)) {
		t.Fatalf("the line: %q %v", w.prefs[0], err)
	}
	digest, err := os.ReadFile(filepath.Join(w.home, ".abox", "state", "prod", PrefsDigestFile))
	if err != nil || len(strings.TrimSpace(string(digest))) != 64 {
		t.Fatalf("the digest: %q %v", digest, err)
	}
	w.run(t, "opencode", "acme/web")
	if len(w.prefs) != 1 || w.opens != 2 {
		t.Fatalf("unchanged, sent again: %d prefs, %d opens", len(w.prefs), w.opens)
	}
	w.tui(t, `{"theme":"opencode"}`)
	w.run(t, "opencode", "acme/web")
	if len(w.prefs) != 2 || w.opens != 3 {
		t.Fatalf("changed, not sent: %d prefs, %d opens", len(w.prefs), w.opens)
	}
	// Claude Code sends no tui.json: a change of what goes, sent once
	w.run(t, "claude", "-c")
	w.run(t, "claude", "-c")
	if len(w.prefs) != 3 || strings.Contains(w.prefs[2], "tui.json") {
		t.Fatalf("Claude Code's prefs: %q", w.prefs)
	}
	w.noSecretsInArgv(t, tui)
}

// The box refuses a first clone for want of an identity (its account lost it): the client sends it once and opens
// again.
func TestTheClientSendsItsPrefsWhenTheBoxLacksTheIdentity(t *testing.T) {
	w := newSSHWorld(t)
	w.run(t, "opencode", "acme/web")

	w.refuse = 1
	w.run(t, "opencode", "acme/web")
	if len(w.prefs) != 2 || w.opens != 3 {
		t.Fatalf("after a refusal: %d prefs, %d opens", len(w.prefs), w.opens)
	}
	const words = "abox: the box did not keep your git name and email, which the first open of a repository needs to clone it. " +
		"Run abox opencode acme/web again\n"
	if strings.Contains(w.h.Err.String(), "git name and email") {
		t.Errorf("words before the retry: %q", w.h.Err.String())
	}
	w.refuse = 2 // refused again after the prefs: said here (the box says nothing to a client), not sent a third time
	if code := w.h.Run(w.reg, "-b", "prod", "opencode", "acme/web"); code != NoIdentityCode || len(w.prefs) != 3 || w.opens != 5 {
		t.Fatalf("refused twice: %d, %d prefs, %d opens", code, len(w.prefs), w.opens)
	}
	if !strings.HasSuffix(w.h.Err.String(), words) {
		t.Errorf("the client's words: %q", w.h.Err.String())
	}
	w.noSecretsInArgv(t, "")
}

// The identity is checked here, before ssh: its words name the key, the fix and the call to run again, in this
// machine's form for the box (abox -b lab on a box that is not the default).
func TestTheClientChecksTheIdentityBeforeSSH(t *testing.T) {
	for _, c := range []struct {
		missing string
		args    []string
		want    string
	}{
		{"user.email", []string{"-b", "prod", "opencode", "acme/web"}, "abox: git has no user.email on this computer. " +
			"Run git config --global user.email YOU@EXAMPLE.COM, then run abox opencode acme/web again.\n"},
		{"user.name", []string{"-b", "prod", "claude"}, "abox: git has no user.name on this computer. " +
			`Run git config --global user.name "YOUR NAME", then run abox claude again.` + "\n"},
		{"user.name", []string{"-b", "lab", "opencode", "acme/web"}, "abox: git has no user.name on this computer. " +
			`Run git config --global user.name "YOUR NAME", then run abox -b lab opencode acme/web again.` + "\n"},
	} {
		w := newSSHWorld(t, c.missing)
		code := w.h.Run(w.reg, c.args...)
		if code == 0 || w.h.Err.String() != c.want {
			t.Errorf("%s: %d %q", c.missing, code, w.h.Err.String())
		}
		if slices.ContainsFunc(w.h.Runner.Calls(), func(c string) bool { return strings.HasPrefix(c, "ssh") }) {
			t.Errorf("%s: ssh ran", c.missing)
		}
	}
}

// A tui.json that cannot go is left out with a warning; the session opens.
func TestTheClientSkipsATUIItCannotSend(t *testing.T) {
	for body, warning := range map[string]string{
		"{":                                "tui.json is not valid JSON, so the session opens without it",
		strings.Repeat(" ", MaxTUI) + "{}": "tui.json is larger than 16 KiB, so the session opens without it",
	} {
		w := newSSHWorld(t)
		w.tui(t, body)
		w.run(t, "opencode", "acme/web")
		if len(w.prefs) != 1 || strings.Contains(w.prefs[0], "tui.json") || !strings.Contains(w.h.Err.String(), "abox: warning: ") ||
			!strings.Contains(w.h.Err.String(), warning) {
			t.Errorf("%.20q: %q %q", body, w.prefs, w.h.Err.String())
		}
	}
}

// Without a terminal the open is refused before anything goes to the box: no session.prefs first.
func TestTheClientWithNoTerminalSendsNoPrefs(t *testing.T) {
	w := newSSHWorld(t)
	w.h.Env.InTTY = false
	code := w.h.Run(w.reg, "-b", "prod", "opencode", "acme/web")
	if code == 0 || !strings.Contains(w.h.Err.String(), "needs a terminal") {
		t.Fatalf("no terminal: %d %q", code, w.h.Err.String())
	}
	if slices.ContainsFunc(w.h.Runner.Calls(), func(c string) bool { return strings.HasPrefix(c, "ssh") }) {
		t.Errorf("ssh ran: %q", w.h.Runner.Calls())
	}
}
