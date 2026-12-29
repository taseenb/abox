package extcmd

import (
	"context"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
)

// forward runs `ext VERB ARGS` on the box this machine names, as root, for a client-run verb whose box asks: over ssh -t
// on this terminal (the box writes its hints in this machine's form there); else (cli.Env.NoTerminalForBox: no terminal
// here, ABOX_NON_INTERACTIVE=1, or --json) without one, the box's hints relayed here in this machine's form, never in
// its JSON, which is the command's whole answer.
func forward(ctx context.Context, e *cli.Env, client *remote.Client, verb string, args []string) error {
	b, err := client.Box(e.BoxName)
	if err != nil {
		return err
	}
	if e.JSON {
		args = append(args, "--json")
	}
	req := remote.Request{From: e, Box: b, Verb: []string{"ext", verb}, Args: args, Mode: remote.ModeInteractive, Root: true}
	s := e.Session
	if e.NoTerminalForBox(e.JSON) != "" {
		req.NoTerminal = true
		var done func()
		s, done = e.RelayHints(b.Name, !e.JSON)
		defer done()
	}
	_, err = client.Exec(ctx, s, req)
	e.JSON = false // the box wrote the answer, its JSON too: nothing of this machine's follows it
	return flow.WithExitCode(err)
}
