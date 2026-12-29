package cli_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// quietRegistry: "sync [fails|step-fails]" opts into the short output: one step whose work writes an info line (an
// apply.Box's), a line of its own and a warning.
func quietRegistry() *cli.Registry {
	reg := cli.NewRegistry()
	reg.Add(cli.Simple(cli.Spec{Path: []string{"sync"}, Args: "[MODE]", Summary: "s", Where: cli.Anywhere},
		func(_ context.Context, e *cli.Env, args []string) (cli.Result, error) {
			mode := strings.Join(args, "")
			q, done := e.Quiet()
			b := &apply.Box{S: q.Session}
			q.Step("Writing the configuration", func() (bool, string) {
				b.Info("wrote /etc/abox/config.json")
				fmt.Fprintln(q.Out, "1 file changed")
				q.Warnf("careful")
				if mode == "step-fails" {
					return false, "Could not write the configuration"
				}
				return true, "Wrote the configuration"
			})
			if mode == "fails" {
				return nil, done(errors.New("it broke"))
			}
			return cli.Say("Applied"), done(nil)
		}))
	return reg
}

// ttyPrompter asks as sudo's password prompt does: on the terminal itself, not through the command's writers; seen is
// what the terminal held then.
type ttyPrompter struct {
	term *clitest.Buffer
	seen string
}

func (p *ttyPrompter) Ask(string) (string, error) { return "", sys.ErrNoInput }

func (p *ttyPrompter) Password(q string) (secret.Secret, error) {
	p.seen = p.term.String()
	_, _ = p.term.Write([]byte(q + "\n"))
	return secret.New([]byte("pw")), nil
}

// A prompt under a quiet command's spinner holds it: the spinner is cleared and no frame is drawn over the question.
func TestAPromptUnderAQuietSpinnerHoldsIt(t *testing.T) {
	reg := cli.NewRegistry()
	reg.Add(cli.Simple(cli.Spec{Path: []string{"ask"}, Summary: "s", Where: cli.Anywhere},
		func(_ context.Context, e *cli.Env, _ []string) (cli.Result, error) {
			q, done := e.Quiet()
			end := q.Progress.Start("Asking abox")
			pw, err := q.Prompt.Password("[sudo] password for box: ")
			end(false, "")
			if err != nil || pw.IsEmpty() {
				return nil, done(errors.New("no password"))
			}
			return cli.Say("Answered"), done(nil)
		}))
	h := clitest.New(onABox(t, nil))
	p := &ttyPrompter{term: &h.Err} // the terminal is standard error (Run makes it TermErr)
	h.Env.Prompt, h.Env.ErrTTY = p, true
	if code := h.Run(reg, "ask"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
	if !strings.Contains(p.seen, "Asking abox") || !strings.HasSuffix(p.seen, "\r\x1b[2K") {
		t.Errorf("the terminal when the prompt asked: %q (want the spinner cleared)", p.seen)
	}
}

// Quiet: the steps and the work's own lines show, the info lines are the details: held (shown under Details: when the
// command or a step fails), live with -v, never inside --json.
func TestAQuietCommandShowsItsStepsAndHoldsTheDetails(t *testing.T) {
	const info = "   wrote /etc/abox/config.json\n"
	for _, c := range []struct {
		args           string
		code           int
		stdout, stderr string
	}{
		{"sync", 0, "1 file changed\n✓ Wrote the configuration\nApplied\n", "abox: warning: careful\n"},
		{"-v sync", 0, info + "1 file changed\n✓ Wrote the configuration\nApplied\n", "abox: warning: careful\n"},
		{"sync fails", 1, "1 file changed\n✓ Wrote the configuration\n", "abox: warning: careful\nabox: it broke\nDetails:\n" + info},
		{"sync step-fails", 0, "1 file changed\n✗ Could not write the configuration\nApplied\n",
			"abox: warning: careful\nDetails:\n" + info},
		{"sync -v fails", 1, info + "1 file changed\n✓ Wrote the configuration\n", "abox: warning: careful\nabox: it broke\n"},
		{"sync --json", 0, "{\"message\":\"Applied\"}\n", "1 file changed\nabox: warning: careful\n"},
		{"-v sync --json", 0, "{\"message\":\"Applied\"}\n", info + "1 file changed\nabox: warning: careful\n"},
	} {
		h := clitest.New(onABox(t, nil))
		code := h.Run(quietRegistry(), strings.Fields(c.args)...)
		if code != c.code || h.Out.String() != c.stdout || h.Err.String() != c.stderr {
			t.Errorf("%s: exit %d\nstdout %q\nstderr %q", c.args, code, h.Out.String(), h.Err.String())
		}
	}
}
