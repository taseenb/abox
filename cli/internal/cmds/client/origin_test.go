package client

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// ownRequests: forwardClient's verbs, and two commands run here that send one by hand: "send VERB" as it is, "quiet
// VERB" from a quiet command's step.
func ownRequests(t *testing.T) (*clitest.Harness, *cli.Registry) {
	t.Helper()
	h, reg := forwardClient(t)
	client := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	send := func(ctx context.Context, e *cli.Env, verb []string) error {
		b, err := client.Box(e.BoxName)
		if err != nil {
			return err
		}
		_, err = client.Exec(ctx, e.Session, remote.Request{From: e, Box: b, Verb: verb, Mode: remote.ModePassthrough})
		return err
	}
	reg.Add(cli.Simple(cli.Spec{Path: []string{"send"}, Args: "VERB", Summary: "s", Where: cli.OnBox, Remote: cli.RemoteLocal},
		func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
			return nil, send(ctx, e, args)
		}),
		cli.Simple(cli.Spec{Path: []string{"quiet"}, Args: "VERB", Summary: "q", Where: cli.OnBox, Remote: cli.RemoteLocal},
			func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
				q, done := e.Quiet()
				var err error
				q.Step("Sending", func() (bool, string) { err = send(ctx, q, args); return err == nil, "Sent" })
				return nil, done(err)
			}))
	return h, reg
}

// A request a command sends by hand carries the client's options as the relay's do: -v once, --client-term for a verb
// with steps when this standard error is a terminal (the box's spinner drawn here; a quiet command's own spinner runs
// instead, the box's finished steps above it), --client-box for a verb that shows its box.
func TestACommandsOwnRequestCarriesTheClientsOptions(t *testing.T) {
	for _, c := range []struct {
		args       string
		errTTY     bool
		want, nope string
	}{
		{"-b prod -v send plain", false, " abox -v plain", "--client-term"},
		{"-b prod send plain -v", false, " abox -v plain", "--client"},
		{"-b prod send plain", true, " abox plain", " -v "},
		{"-b prod send steps", true, " abox --client-term steps", " -v "},
		{"-b prod send steps", false, " abox steps", "--client-term"},
		{"-b prod -v send view", false, " abox -v --client-box=prod view", "--client-term"},
		{"-b prod quiet steps", true, " abox steps", "--client-term"},
	} {
		h, reg := ownRequests(t)
		h.Env.ErrTTY = c.errTTY
		h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).
			Prints("✓ Applied · nothing to restart (1.0 s)\n").
			Complains("\x1eabox-progress start Applying the configuration\n\x1eabox-progress stop\n")
		if code := h.Run(reg, strings.Fields(c.args)...); code != 0 {
			t.Fatalf("%s: exit %d, stderr %q", c.args, code, h.Err.String())
		}
		ssh := sshCommand(t, h)
		if !strings.Contains(ssh, c.want) || strings.Contains(ssh, c.nope) || strings.Count(ssh, " -v ") > 1 {
			t.Errorf("%s: %s", c.args, ssh)
		}
		errOut := ansi.Strip(h.Err.String())
		if c.errTTY && strings.Contains(c.want, "--client-term") &&
			(!strings.Contains(errOut, "Applying the configuration") || strings.Contains(errOut, "abox-progress")) {
			t.Errorf("%s: the box's spinner is not drawn here: %q", c.args, errOut)
		}
		if !strings.Contains(h.Out.String(), "✓ Applied · nothing to restart (1.0 s)\n") {
			t.Errorf("%s: stdout %q", c.args, h.Out.String())
		}
		if strings.HasPrefix(c.args, "-b prod quiet") && !strings.Contains(h.Out.String(), "✓ Sent") {
			t.Errorf("%s: the command's own step: %q", c.args, h.Out.String())
		}
	}
}

// Every request this client builds for an abox verb names its origin (Request.From), so the client's options reach the
// box; a program's (the installer's) takes none.
func TestEveryHandBuiltRequestNamesItsOrigin(t *testing.T) {
	literal := regexp.MustCompile(`remote\.Request\{[^}]*`)
	found := 0
	err := filepath.WalkDir("../..", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range literal.FindAllString(string(data), -1) {
			found++
			if !strings.Contains(m, "From:") && !strings.Contains(m, "Program:") {
				t.Errorf("%s: %s… names no origin (From: the command's cli.Env)", path, m)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 28 {
		t.Errorf("only %d requests found: the walk missed the sources", found)
	}
}
