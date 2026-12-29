package client

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// forwardClient: box prod registered; "steps" shows its steps (Progress), "plain" does not.
func forwardClient(t *testing.T) (*clitest.Harness, *cli.Registry) {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "USER": "t"})
	reg, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	Install(h.Env, remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv)))
	r := cli.NewRegistry()
	none := func(context.Context, *cli.Env, []string) (cli.Result, error) { return nil, nil }
	r.Add(cli.Simple(cli.Spec{Path: []string{"steps"}, Args: "[X]", Summary: "s", Where: cli.OnBox, Remote: cli.RemotePassthrough, Progress: true}, none),
		cli.Simple(cli.Spec{Path: []string{"plain"}, Args: "[X]", Summary: "p", Where: cli.OnBox, Remote: cli.RemotePassthrough}, none),
		cli.Simple(cli.Spec{Path: []string{"ask"}, Summary: "a", Where: cli.OnBox, Remote: cli.RemoteInteractive, Progress: true}, none),
		cli.Simple(cli.Spec{Path: []string{"view"}, Summary: "v", Where: cli.OnBox, Remote: cli.RemoteInteractive, ShowsBox: true}, none))
	return h, r
}

// A command that shows the box gets the registry's name for it, chosen by -b or as the default, and so does one run
// over ssh -t (its hints reach this terminal straight: the box writes them in this machine's form); no other does.
func TestTheClientNamesTheBoxToACommandThatShowsIt(t *testing.T) {
	for _, c := range []struct {
		args       string
		inTTY      bool
		want, nope string
	}{
		{"-b prod view", true, " abox --client-box=prod view", "--client-term"},
		{"view", false, " abox --client-box=prod view", " -v "},
		{"-v view", true, " abox -v --client-box=prod view", "--client-term"},
		{"-b prod ask", true, " abox --client-box=prod ask", "--client-term"},
		{"-b prod ask", false, " abox ask", "--client-box"},
		{"-b prod steps x", false, " abox steps x", "--client-box"},
	} {
		h, reg := forwardClient(t)
		boxes, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(h.Env.Getenv("XDG_CONFIG_HOME"), "abox", "boxes.json"))
		if err == nil {
			err = boxes.SetDefault("prod")
		}
		if err == nil {
			err = boxes.Save()
		}
		if err != nil {
			t.Fatal(err)
		}
		h.Env.InTTY = c.inTTY
		h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints("")
		if code := h.Run(reg, strings.Fields(c.args)...); code != 0 {
			t.Fatalf("%s: exit %d, stderr %q", c.args, code, h.Err.String())
		}
		if ssh := sshCommand(t, h); !strings.Contains(ssh, c.want) || strings.Contains(ssh, c.nope) {
			t.Errorf("%s: %s", c.args, ssh)
		}
	}
}

func sshCommand(t *testing.T, h *clitest.Harness) string {
	t.Helper()
	for _, c := range h.Runner.Calls() {
		if strings.HasPrefix(c, "ssh ") {
			return c
		}
	}
	t.Fatalf("no ssh: %v", h.Runner.Calls())
	return ""
}

// -v reaches the box before the verb; a terminal's standard error asks the box to relay its spinner, for a command with
// steps run without ssh -t only.
func TestTheClientForwardsVerboseAndItsTerminal(t *testing.T) {
	for _, c := range []struct {
		args       string
		errTTY     bool
		inTTY      bool
		want, nope string
	}{
		{"-b prod -v steps x", false, false, " abox -v steps x", "--client-term"},
		{"-b prod steps x --verbose", false, false, " abox -v steps x", "--verbose"},
		{"-b prod -v steps -v x", false, false, " abox -v steps x", " -v steps -v"},
		{"-b prod steps -- -v", false, false, " abox steps -- -v", "abox -v"},
		{"-b prod steps x", true, false, " abox --client-term steps x", " -v "},
		{"-b prod -v steps --json", true, false, " abox -v steps --json", "--client-term"},
		{"-b prod plain x", true, false, " abox plain x", "--client-term"},
		{"-b prod ask", true, true, " abox --client-box=prod ask", "--client-term"},
		{"-b prod ask", true, false, " abox --client-term ask", "-t "},
	} {
		h, reg := forwardClient(t)
		h.Env.ErrTTY, h.Env.InTTY = c.errTTY, c.inTTY
		h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints("")
		if code := h.Run(reg, strings.Fields(c.args)...); code != 0 {
			t.Fatalf("%s: exit %d, stderr %q", c.args, code, h.Err.String())
		}
		ssh := sshCommand(t, h)
		if !strings.Contains(ssh, c.want) || strings.Contains(ssh, c.nope) {
			t.Errorf("%s: %s", c.args, ssh)
		}
	}
}

// The box's relayed spinner is drawn on this terminal; its other text passes, made safe, and no event shows.
func TestTheBoxsSpinnerIsDrawnHere(t *testing.T) {
	h, reg := forwardClient(t)
	h.Env.ErrTTY = true
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).
		Prints("✓ Applied · nothing to restart (1.0 s)\n").
		Complains("\x1eabox-progress start Applying the configuration\nabox: warning: careful \x1b[2J\n\x1eabox-progress stop\n")
	if code := h.Run(reg, "-b", "prod", "steps"); code != 0 {
		t.Fatalf("exit %d: %q", code, h.Err.String())
	}
	errOut := ansi.Strip(h.Err.String())
	if !strings.Contains(errOut, "⠋ Applying the configuration") || !strings.Contains(errOut, "abox: warning: careful ?[2J\n") ||
		strings.Contains(errOut, "\x1e") || strings.Contains(errOut, "abox-progress") {
		t.Errorf("stderr %q", errOut)
	}
	if h.Out.String() != "✓ Applied · nothing to restart (1.0 s)\n" {
		t.Errorf("stdout %q", h.Out.String())
	}
}

// ABOX_NON_INTERACTIVE=1 on a client is no terminal for the box either, nor is a JSON answer: an asking verb goes
// without ssh -t (the box gives its usage error instead of asking), and a verb that needs a terminal is refused here.
func TestNonInteractiveReachesTheBox(t *testing.T) {
	for _, c := range []struct {
		set     string
		json    bool
		wantTTY bool
	}{{"", false, true}, {"1", false, false}, {"", true, false}} {
		h, reg := forwardClient(t)
		reg.Add(cli.Simple(cli.Spec{Path: []string{"screen"}, Summary: "s", Where: cli.OnBox, Remote: cli.RemoteInteractive,
			TerminalOnly: "It draws a full screen"}, func(context.Context, *cli.Env, []string) (cli.Result, error) { return nil, nil }))
		getenv := h.Env.Getenv
		h.Env.Getenv = func(k string) string {
			if k == "ABOX_NON_INTERACTIVE" {
				return c.set
			}
			return getenv(k)
		}
		h.Env.InTTY, h.Env.ErrTTY = true, true
		h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints("")
		args := []string{"-b", "prod", "ask"}
		if c.json {
			args = append(args, "--json")
		}
		if code := h.Run(reg, args...); code != 0 {
			t.Fatalf("%q: exit %d, stderr %q", c.set, code, h.Err.String())
		}
		if ssh := sshCommand(t, h); strings.Contains(ssh, " -t ") != c.wantTTY {
			t.Errorf("ABOX_NON_INTERACTIVE=%q, --json %v: %s", c.set, c.json, ssh)
		}
		if !c.wantTTY {
			h.Err.Reset()
			screen := []string{"-b", "prod", "screen"}
			why := "with ABOX_NON_INTERACTIVE=1 it gets none. It draws a full screen"
			if c.json {
				screen, why = append(screen, "--json"), "with --json it gets none. It draws a full screen"
			}
			if code := h.Run(reg, screen...); code == 0 || !strings.Contains(h.Err.String(), "abox: screen needs a terminal, but "+why) {
				t.Errorf("a terminal-only verb: exit %d, %q", code, h.Err.String())
			}
		}
	}
}

// TerminalOnlyWords: one command whose verbs differ (harness files) is refused here only for the words that need a
// terminal; the others go without ssh -t, a flag's value never read as a verb.
func TestATerminalOnlyVerbOfOneCommand(t *testing.T) {
	h, reg := forwardClient(t)
	reg.Add(cli.Define(cli.Spec{Path: []string{"files"}, Args: "[VERB] [NAME]", Summary: "f", Where: cli.OnBox, Remote: cli.RemoteInteractive,
		TerminalOnly: "It opens an editor", TerminalOnlyWords: func(w []string) bool { return len(w) > 0 && w[0] == "new" }},
		func(fs *flag.FlagSet, r *struct{ harness string }) { fs.StringVar(&r.harness, "harness", "", "h") },
		func(context.Context, *cli.Env, *struct{ harness string }, []string) (cli.Result, error) {
			return nil, nil
		}))
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints("")
	for _, c := range []struct {
		args    []string
		refused bool
	}{
		{[]string{"files", "--json"}, false},
		{[]string{"files", "list", "--json"}, false},
		{[]string{"files", "--harness", "new", "--json"}, false}, // new is --harness's value
		{[]string{"files", "new", "agent", "x", "--json"}, true},
		{[]string{"files", "--harness", "oc", "new", "x", "--json"}, true},
	} {
		h.Err.Reset()
		code := h.Run(reg, append([]string{"-b", "prod"}, c.args...)...)
		if refused := strings.Contains(h.Err.String(), "files needs a terminal"); refused != c.refused || refused && code == 0 {
			t.Errorf("%v: exit %d, %q", c.args, code, h.Err.String())
		}
	}
}

// Over the fake ssh -t, a box verb's hints reach this terminal in this machine's form: this machine names the box
// (--client-box) and the box, its streams a terminal's, writes its lines in that form; without ssh -t this machine
// rewrites what it reads (its default box: `abox VERB`).
func TestTheBoxsHintsReachThisTerminalInItsForm(t *testing.T) {
	for _, tty := range []bool{true, false} {
		h, reg := forwardClient(t)
		reg.Add(cli.Simple(cli.Spec{Path: []string{"added"}, Summary: "a", Where: cli.OnBox, Remote: cli.RemoteInteractive},
			func(_ context.Context, e *cli.Env, _ []string) (cli.Result, error) {
				fmt.Fprintln(e.Out, "added mise")
				fmt.Fprintln(e.Out, "sudo abox ext status mise shows its health")
				return nil, nil
			}))
		root := clitest.MakeBox(t, t.TempDir())
		h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Responds(func(c sys.Cmd) sys.Result {
			box := clitest.New(map[string]string{"ABOX_ROOT": root}) // the box, its streams the session's
			terminal := slices.Contains(c.Args, "-t")
			box.Env.InTTY, box.Env.OutTTY, box.Env.ErrTTY = terminal, terminal, terminal
			code := box.Run(reg, strings.Fields(c.Args[len(c.Args)-1])[1:]...)
			return sys.Result{ExitCode: code, Stdout: []byte(box.Out.String() + box.Err.String())}
		})
		h.Env.InTTY, h.Env.ErrTTY = tty, tty
		want := "added mise\nabox -b prod ext status mise shows its health\n" // the box's, over ssh -t
		if !tty {
			want = "added mise\nabox ext status mise shows its health\n" // prod is the default box
		}
		if code := h.Run(reg, "-b", "prod", "added"); code != 0 || h.Out.String() != want {
			t.Errorf("ssh -t %v: exit %d, stdout %q, stderr %q", tty, code, h.Out.String(), h.Err.String())
		}
	}
}

// A box failure that printed its own error ends with its code only; one that printed nothing keeps the line.
func TestAFailureTheBoxShowedEndsWithItsCodeOnly(t *testing.T) {
	h, r := forwardClient(t)
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Exits(3).Complains("abox: no such thing\n")
	if code := h.Run(r, "-b", "prod", "plain"); code != 3 {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
	if got := h.Err.String(); !strings.Contains(got, "no such thing") || strings.Contains(got, "the command failed") {
		t.Fatalf("stderr %q", got)
	}

	h, r = forwardClient(t)
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Exits(3)
	if code := h.Run(r, "-b", "prod", "plain"); code != 3 || !strings.Contains(h.Err.String(), "the command failed on prod") {
		t.Fatalf("exit %d: %q", code, h.Err.String())
	}
}
