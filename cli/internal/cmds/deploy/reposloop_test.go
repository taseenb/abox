package deploy

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// Enter runs the wizard, a yes runs it again, anything else ends; a failing wizard is said and the loop goes on.
func TestTheInstallEndsWithTheWizardInALoop(t *testing.T) {
	h := clitest.New(nil)
	runs := 0
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "/opt/abox/bin/abox" }).Responds(func(c sys.Cmd) sys.Result {
		runs++
		if runs == 2 {
			return sys.Result{ExitCode: 1}
		}
		return sys.Result{}
	})
	ask := &systest.FakePrompter{Answers: []string{"", "y", "n"}}
	h.Env.TermOut, h.Env.TermErr = &bytes.Buffer{}, &bytes.Buffer{}
	reposLoop(context.Background(), h.Env, ask, "/opt/abox/bin/abox", "sudo abox ", "repos", "add")
	if runs != 2 || strings.Join(ask.Questions, "|") != "Add a repository? [Y/n] |Add another repository? [y/N] |Add another repository? [y/N] " {
		t.Fatalf("%d runs, questions %q", runs, ask.Questions)
	}
	if !strings.Contains(h.Err.String(), "the repository was not added. Try again with sudo abox repos add\n") || !strings.Contains(h.Out.String(), "Add one later with sudo abox repos add\n") {
		t.Errorf("out %q err %q", h.Out.String(), h.Err.String())
	}
	for _, c := range h.Runner.Recorded() {
		if c.Cmd.Describe() != "/opt/abox/bin/abox repos add" {
			t.Errorf("call %q", c.Cmd.Describe())
		}
		// the wizard asks on the terminal: the command's own standard streams, not its writers
		if c.Cmd.Stdin != h.Env.In || c.Cmd.Stdout != h.Env.TermOut || c.Cmd.Stderr != h.Env.TermErr {
			t.Errorf("the wizard's streams: %+v", c.Cmd)
		}
	}
	for _, answers := range [][]string{{"n"}, nil} {
		h := clitest.New(nil)
		reposLoop(context.Background(), h.Env, &systest.FakePrompter{Answers: answers}, "/opt/abox/bin/abox", "sudo abox ", "repos", "add")
		if len(h.Runner.Calls()) != 0 {
			t.Errorf("%q: ran %q", answers, h.Runner.Calls())
		}
	}
}
