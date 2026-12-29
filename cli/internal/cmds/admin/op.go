package admin

import (
	"context"
	"flag"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// opCommand is `abox admin op NAME`, a client's way to the box's catalog (`abox -b BOX ask`): a JSON line in, one line
// out, nothing asked. A streaming operation (abox.ask_stream)
// writes its event lines as they come, a beat line after each quiet second, then the final line. --ask: a client
// applies an answer's proposal (abox ask), so the audit line says via "ask".
func opCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"admin", "op"},
		Args:    "NAME",
		Summary: "(run by a client) one operation of the catalog: its arguments on standard input, its answer on standard output",
		Where:   cli.Anywhere,
		Needs:   cli.NeedRoot | cli.NeedInstalled,
		NoJSON:  true,
		Hidden:  true,
	}, func(fs *flag.FlagSet, fromAsk *bool) {
		fs.BoolVar(fromAsk, "ask", false, cli.HiddenFlag+"the change is an answer's proposal (abox ask): its audit line says so")
	}, func(ctx context.Context, e *cli.Env, fromAsk *bool, args []string) (cli.Result, error) {
		if len(args) != 1 {
			return nil, flow.Usagef("admin op takes one operation's name")
		}
		// the client may go: SIGPIPE handled (not ignored) fails a write instead of killing the operation unaudited
		signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
		answer := runOp(ctx, e, args[0], *fromAsk)
		if _, err := e.Out.Write(append(answer.Line(), '\n')); err != nil {
			return nil, err
		}
		if !answer.OK {
			return nil, &flow.ExitError{Code: 1}
		}
		return nil, nil
	})
}

// opBeat: how often a quiet stream tells its caller it runs.
const opBeat = time.Second

func runOp(ctx context.Context, e *cli.Env, name string, fromAsk bool) ops.Answer {
	op, ok := ops.Lookup(name)
	if !ok {
		if p, err := e.BoxPaths(ctx, false); err == nil {
			op, ok = ops.LookupIn(e.FS, p)(name)
		}
	}
	if !ok || op.Callback || strings.HasPrefix(name, "test.") || strings.HasPrefix(name, "local.") {
		return ops.Fail("", ops.BadRequest("no operation %s", name))
	}
	// the arguments may carry a secret: wiped once the operation has its own copy
	line, err := ops.ReadRequest(e.In)
	defer secret.Wipe(line)
	if err != nil {
		return ops.Fail("", err)
	}
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return ops.Fail("", err)
	}
	d := ops.CLIDeps(ctx, e.Session, p, e.Warnf)
	d.Actor.Ask = fromAsk
	// the credential code's lines go to stderr (stdout holds only the answer); nobody is asked
	env := *e
	env.Out, env.In, env.Prompt = e.Err, strings.NewReader(""), sys.NoPrompt{}
	d.Env = &env.Env
	if op.Stream != nil {
		// its event lines on standard output as they come; a beat each second finds a client gone (sshd closes the
		// output) and ends the operation, as a cancellable operation's spaces do
		return ops.HandleStreamBeat(ctx, d, op, ops.Request{Args: line}, e.Out, opBeat)
	}
	args, err := op.Decode(line)
	if err != nil {
		return ops.Fail("", err)
	}
	res, err := ops.Do(ctx, d, op, args)
	if err != nil {
		return ops.Fail("", err)
	}
	return ops.Answer{OK: true, Result: res}
}
