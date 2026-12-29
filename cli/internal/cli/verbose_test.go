package cli_test

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
)

type said struct{ fail bool }

// verboseRegistry: "tell" writes a detail and fails with --fail; "pass" forwards its words untouched.
func verboseRegistry(seen *[]string) *cli.Registry {
	reg := cli.NewRegistry()
	reg.Add(
		cli.Define(cli.Spec{Path: []string{"tell"}, Args: "[WORD]", Summary: "tell", Where: cli.Anywhere, Remote: cli.RemoteDecode,
			Decode: cli.DecodeAs[*cli.Notice]},
			func(fs *flag.FlagSet, r *said) { fs.BoolVar(&r.fail, "fail", false, "fail") },
			func(_ context.Context, e *cli.Env, r *said, args []string) (cli.Result, error) {
				*seen = append(*seen, fmt.Sprintf("verbose=%v args=%q", e.Verbose, args))
				fmt.Fprintln(e.Details(), "   wrote /etc/abox/config.json")
				if r.fail {
					return nil, errors.New("it broke")
				}
				return cli.Say("done"), nil
			}),
		cli.Simple(cli.Spec{Path: []string{"work"}, Summary: "work", Where: cli.OnBox, Remote: cli.RemotePassthrough, Progress: true},
			func(_ context.Context, e *cli.Env, _ []string) (cli.Result, error) {
				steps := e.Steps()
				defer steps.Close()
				steps.Start("Applying").Done("Applied · nothing to restart")
				return nil, nil
			}),
		cli.Simple(cli.Spec{Path: []string{"pass"}, Summary: "pass", Where: cli.OnBox, Remote: cli.RemotePassthrough, RawArgs: true, NoJSON: true},
			func(_ context.Context, e *cli.Env, args []string) (cli.Result, error) {
				*seen = append(*seen, fmt.Sprintf("verbose=%v args=%q", e.Verbose, args))
				return nil, nil
			}),
	)
	return reg
}

// -v and --verbose before the command or among its options; after -- and among a forwarded verb's words they are words.
func TestVerboseIsAGlobalOption(t *testing.T) {
	for args, want := range map[string]string{
		"tell":                `verbose=false args=[]`,
		"-v tell":             `verbose=true args=[]`,
		"--verbose tell x":    `verbose=true args=["x"]`,
		"tell x -v":           `verbose=true args=["x"]`,
		"tell --verbose x":    `verbose=true args=["x"]`,
		"tell -- -v":          `verbose=false args=["-v"]`,
		"pass -v":             `verbose=false args=["-v"]`,
		"-v pass --verbose a": `verbose=true args=["--verbose" "a"]`,
	} {
		var seen []string
		h := clitest.New(onABox(t, nil))
		if code := h.Run(verboseRegistry(&seen), strings.Fields(args)...); code != 0 || len(seen) != 1 || seen[0] != want {
			t.Errorf("%s: exit %d, %q, want %s (stderr %q)", args, code, seen, want, h.Err.String())
		}
	}
	var seen []string
	h := clitest.New(onABox(t, nil))
	if code := h.Run(verboseRegistry(&seen), "tell", "--verbose=yes"); code != 2 || !strings.Contains(h.Err.String(), "unknown option: --verbose=yes") {
		t.Errorf("a value for -v: %d %q", code, h.Err.String())
	}
	h = clitest.New(onABox(t, nil))
	if code := h.Run(verboseRegistry(&seen), "-v"); code != 0 || !strings.Contains(h.Out.String(), "usage: abox [-b BOX] <command>") {
		t.Errorf("-v alone: %d %q", code, h.Out.String())
	}
}

// Without -v the details are held: shown under Details: after the error when the command fails, never on success.
// With -v they are the output, as they happen.
func TestTheDetailsShowOnFailure(t *testing.T) {
	var seen []string
	for _, c := range []struct {
		args          string
		code          int
		stdout, stder string
	}{
		{"tell", 0, "done\n", ""},
		{"tell --fail", 1, "", "abox: it broke\nDetails:\n   wrote /etc/abox/config.json\n"},
		{"tell -v", 0, "   wrote /etc/abox/config.json\ndone\n", ""},
		{"tell -v --fail", 1, "   wrote /etc/abox/config.json\n", "abox: it broke\n"},
		{"tell --json", 0, "{\"message\":\"done\"}\n", ""},
	} {
		h := clitest.New(onABox(t, nil))
		code := h.Run(verboseRegistry(&seen), strings.Fields(c.args)...)
		if code != c.code || h.Out.String() != c.stdout || h.Err.String() != c.stder {
			t.Errorf("%s: exit %d\nstdout %q\nstderr %q", c.args, code, h.Out.String(), h.Err.String())
		}
	}
}

// Every command's help names -v; the top help says it once.
func TestHelpNamesVerbose(t *testing.T) {
	var seen []string
	for _, args := range [][]string{{"help", "tell"}, {"help", "pass"}, {"help"}} {
		h := clitest.New(onABox(t, nil))
		if code := h.Run(verboseRegistry(&seen), args...); code != 0 || !strings.Contains(h.Out.String(), "-v") ||
			!strings.Contains(h.Out.String(), "--verbose") {
			t.Errorf("%v: %d %q", args, code, h.Out.String())
		}
	}
	h := clitest.New(onABox(t, nil))
	h.Run(verboseRegistry(&seen), "help", "pass")
	if !strings.Contains(h.Out.String(), "before the command's words") {
		t.Errorf("a forwarded verb's -v: %q", h.Out.String())
	}
}

// A client's name for the box reaches the command as a plain name: one holding a control, format or space character is
// dropped (an escape, a direction mark), a long one cut; none came, none. Globals adds it only when given.
func TestTheClientsNameForTheBox(t *testing.T) {
	got := ""
	reg := cli.NewRegistry()
	reg.Add(cli.Simple(cli.Spec{Path: []string{"view"}, Summary: "v", Where: cli.OnBox, Remote: cli.RemoteInteractive, ShowsBox: true},
		func(_ context.Context, e *cli.Env, _ []string) (cli.Result, error) {
			got = e.ClientBox
			return nil, nil
		}))
	long := strings.Repeat("b", 80)
	for args, want := range map[string]string{
		"--client-box=box-1 view": "box-1", "-v --client-box=bôx view": "bôx", "--client-box=" + long + " view": long[:64],
		"--client-box= view": "", "--client-box=a\x1b[2Jb view": "", "--client-box=a‮b view": "", "--client-box=a\tb view": "",
		"view": "",
	} {
		got = "unset"
		h := clitest.New(onABox(t, nil))
		if code := h.Run(reg, strings.Split(args, " ")...); code != 0 || got != want {
			t.Errorf("%q: exit %d, %q (want %q) %s", args, code, got, want, h.Err.String())
		}
	}
	e := &cli.Env{}
	if g := e.Globals(false, ""); len(g) != 0 {
		t.Errorf("nothing to say: %q", g)
	}
	e.Verbose = true
	if g := strings.Join(e.Globals(true, "box-1"), " "); g != "-v --client-term --client-box=box-1" {
		t.Errorf("all: %q", g)
	}
}

// A command's steps: plain lines here without a terminal; events on the raw standard error for a client's terminal.
func TestStepsHereAndForAClient(t *testing.T) {
	var seen []string
	h := clitest.New(onABox(t, nil))
	if code := h.Run(verboseRegistry(&seen), "work"); code != 0 || h.Out.String() != "✓ Applied · nothing to restart\n" || h.Err.String() != "" {
		t.Errorf("here: %d %q %q", code, h.Out.String(), h.Err.String())
	}
	h = clitest.New(onABox(t, nil))
	if code := h.Run(verboseRegistry(&seen), "--client-term", "work"); code != 0 || h.Out.String() != "✓ Applied · nothing to restart (0.0 s)\n" ||
		h.Err.String() != "\x1eabox-progress start Applying\n\x1eabox-progress stop\n" {
		t.Errorf("for a client: %d %q %q", code, h.Out.String(), h.Err.String())
	}
}
