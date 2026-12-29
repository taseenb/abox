package cli_test

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/render"
)

// sessionRegistry: the box's hidden session and alias commands, as root.
func sessionRegistry() *cli.Registry {
	reg := cli.NewRegistry()
	ran := func(_ context.Context, _ *cli.Env, args []string) (cli.Result, error) {
		return cli.Say("ran %v", args), nil
	}
	reg.Add(
		cli.Simple(cli.Spec{Path: cli.SessionPath, Summary: "s", Where: cli.OnBox, Remote: cli.RemoteInteractive, RawArgs: true,
			Hidden: true, Needs: cli.NeedRoot}, ran),
		cli.Simple(cli.Spec{Path: cli.AliasPath, Args: "WORD VERB", Summary: "a", Where: cli.OnBox, Remote: cli.RemoteInteractive,
			Hidden: true, Needs: cli.NeedRoot}, ran),
	)
	return reg
}

// A known alias's refused words are named without the words after its verb (a key typed for login), in any case; a
// plain word after a flag-first session says the repository or project goes first.
func TestAnAliasRefusalEchoesNoKey(t *testing.T) {
	for in, want := range map[string]string{
		"opencode logn sk-ant-k1":      "unknown command: opencode logn. Did you mean abox opencode login?",
		"opencode LOGIN sk-ant-k1":     "unknown command: opencode LOGIN. Did you mean abox opencode login?",
		"claude Logout sk-ant-k1":      "unknown command: claude Logout. Did you mean abox claude logout?",
		"opencode login sk-ant-k1":     "abox opencode login takes no other words. Run abox opencode login -h to see its help",
		"claude login --yes":           "abox claude login takes no other words. Run abox claude login -h to see its help",
		"opencode --session s1 web":    "the repository or project goes right after opencode, before the harness's flags. Run abox opencode OWNER/REPO FLAGS to open it with them",
		"claude --model sk-ant-k1 web": "the repository or project goes right after claude",
		// the files verbs' old words: refused here, naming the files form
		"opencode new agent sk-ant-k1": "unknown command: opencode new. Use abox opencode files new",
		"opencode list --json":         "unknown command: opencode list. Use abox opencode files list",
		"claude edit agent sk-ant-k1":  "unknown command: claude edit. Use abox claude files edit",
		"opencode remove agent x":      "unknown command: opencode remove. Use abox opencode files remove",
	} {
		h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
		code := h.Run(sessionRegistry(), strings.Fields(in)...)
		out := h.Out.String() + h.Err.String()
		if code != 2 || !strings.Contains(out, want) || strings.Contains(out, "sk-ant") || strings.Contains(out, "unknown command: "+in) {
			t.Errorf("%s: %d %q", in, code, out)
		}
	}
}

// A word with a known key's shape, anywhere after an alias, is refused before anything is sent, and never echoed.
func TestAnAliasRefusesAKeyBeforeTheBox(t *testing.T) {
	key := "sk-ant-api03-" + strings.Repeat("a1B2", 8)
	for _, in := range []string{"claude " + key, "opencode " + key, "claude acme/web " + key, "claude login " + key, "claude files new agent " + key,
		"claude acme/web --prompt=" + key, "claude lgoin " + key} {
		h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
		code := h.Run(sessionRegistry(), append([]string{"-b", "b1"}, strings.Fields(in)...)...)
		out := h.Out.String() + h.Err.String()
		if code != 2 || !strings.Contains(out, "takes no key on its command line, so nothing was sent to the box. Run abox provider login ID") ||
			strings.Contains(out, "a1B2") {
			t.Errorf("%s: %d %q", strings.Replace(in, key, "KEY", 1), code, out)
		}
	}
}

// With no box chosen, a release alias needs a box, as abox push does.
func TestAnAliasWithNoBoxNeedsABox(t *testing.T) {
	h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
	code := h.Run(sessionRegistry(), "opencode", "acme/web")
	if want := "abox: opencode needs a box. Run abox -b BOX opencode, or set ABOX_BOX, or run abox default NAME to set a default box\n"; code != 2 ||
		!strings.HasPrefix(h.Err.String(), want) {
		t.Fatalf("%d %q", code, h.Err.String())
	}
}

// On the box without sudo, the root hint names the alias the person typed, never the hidden command.
func TestOnTheBoxTheRootHintNamesTheAlias(t *testing.T) {
	root, _ := fakeBox(t)
	for in, want := range map[string]string{
		"opencode acme/web": "this needs root. Run it with sudo abox opencode\n",
		"claude":            "this needs root. Run it with sudo abox claude\n",
		"opencode login":    "this needs root. Run it with sudo abox opencode login\n",
	} {
		h := clitest.New(map[string]string{"ABOX_ROOT": root})
		h.Env.IsRoot = func() bool { return false }
		code := h.Run(sessionRegistry(), strings.Fields(in)...)
		if code != 1 || !strings.HasSuffix(h.Err.String(), want) || strings.Contains(h.Err.String(), "session open") {
			t.Errorf("%s: %d %q", in, code, h.Err.String())
		}
	}
}

type failing struct{ code int }

func (f failing) Human(w io.Writer, _ *render.Renderer) { fmt.Fprintln(w, "the table") }
func (f failing) ExitCode() int                         { return f.code }

// A result that fails after it is shown is shown, then exits with its code.
func TestAResultsExitCode(t *testing.T) {
	for _, c := range []int{0, 1} {
		reg := cli.NewRegistry()
		reg.Add(cli.Simple(cli.Spec{Path: []string{"go"}, Summary: "g", Where: cli.OnClient},
			func(context.Context, *cli.Env, []string) (cli.Result, error) { return failing{c}, nil }))
		h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
		if code := h.Run(reg, "go"); code != c || h.Out.String() != "the table\n" {
			t.Errorf("%d: %d %q", c, code, h.Out.String())
		}
	}
}
