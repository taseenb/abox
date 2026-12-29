package sessioncmd

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/flow"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func isUsage(err error) bool {
	var u *flow.UsageError
	return errors.As(err, &u)
}

// The verb's words: one unit, its option before --, the harness's words after it. The identity and tui.json are no
// option of it: session.prefs carries them, on standard input.
func TestTheSessionsWordsParse(t *testing.T) {
	r, err := ParseOpen([]string{"acme/web", "--harness", "opencode", "--", "-c", "--", "x"})
	if err != nil || r.Unit != "acme/web" || r.Harness != "opencode" || !slices.Equal(r.Args, []string{"-c", "--", "x"}) {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err := ParseOpen([]string{"--harness", "claude-code"}); err != nil || r.Unit != "" || r.Args != nil {
		t.Fatalf("the picker: %+v %v", r, err)
	}
	for args, want := range map[string]string{
		"acme/web":                                   "needs --harness ID",
		"a b --harness opencode":                     "takes one repository or project, got a and b",
		"--harness opencode -c":                      "has no option -c. Put the harness's own flags after --",
		"--harness opencode --key=sk-secret":         "has no option --key.",
		"--harness":                                  "--harness needs a value",
		"--harness opencode --git-name=Ada":          "has no option --git-name.",
		"--harness opencode --git-email=a@b.test":    "has no option --git-email.",
		"--harness opencode --tui-json=" + b64("{}"): "has no option --tui-json.",
	} {
		_, err := ParseOpen(strings.Fields(args))
		if !isUsage(err) || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "sk-secret") ||
			strings.Contains(err.Error(), "a@b.test") {
			t.Errorf("%.60s: %v, want %q", args, err, want)
		}
	}
}

type world struct {
	h     *clitest.Harness
	home  string
	calls [][]string
}

// newWorld: a client with the box "prod" (sent words recorded), git answering user.name and user.email.
func newWorld(t *testing.T) *world {
	w := &world{home: t.TempDir()}
	w.h = clitest.New(map[string]string{"HOME": w.home})
	w.h.Env.KnownBox = func(name string) (bool, error) { return name == "prod", nil }
	w.h.Env.Remote = func(_ context.Context, _ *cli.Env, box string, c *cli.Command, args []string) (cli.Result, error) {
		w.calls = append(w.calls, append([]string{box, c.Name()}, args...))
		return nil, nil
	}
	w.h.Runner.On("git", "config", "--get", "user.name").Prints("Ada Lovelace\n")
	w.h.Runner.On("git", "config", "--get", "user.email").Prints("ada@example.com\n")
	return w
}

func registry() *cli.Registry {
	reg := cli.NewRegistry()
	reg.Add(cli.Simple(cli.Spec{Path: cli.AliasPath, Summary: "a", Where: cli.OnBox, Remote: cli.RemoteInteractive, Hidden: true}, nil))
	Register(reg, nil)
	return reg
}

func (w *world) tui(t *testing.T, body string) {
	dir := filepath.Join(w.home, ".config", "opencode")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tui.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// On the box itself the alias form runs here: no git identity, no prefs; the handler gets the request.
func TestTheAliasOnTheBoxOpensTheSession(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	h.Env.IsRoot = func() bool { return true }
	h.Env.InTTY = true
	var got []OpenRequest
	saved := Open
	Open = func(_ context.Context, _ *cli.Env, r OpenRequest) error { got = append(got, r); return nil }
	t.Cleanup(func() { Open = saved })
	if code := h.Run(registry(), "opencode", "acme/web", "-c"); code != 0 {
		t.Fatalf("%d %s", code, h.Err.String())
	}
	if len(got) != 1 || got[0].Unit != "acme/web" || got[0].Harness != "opencode" ||
		!slices.Equal(got[0].Args, []string{"-c"}) {
		t.Fatalf("%+v", got)
	}
}
