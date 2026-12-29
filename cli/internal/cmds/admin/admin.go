// Package admin holds `abox admin serve`, run as root by abox-admin@.service: one request per connection, from the web
// server's unit alone, with an operation of the catalog (ops) and nothing else. A stream ends
// when the web server closes the connection.
package admin

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

func Register(reg *cli.Registry) {
	reg.Add(serveCommand(), opCommand())
}

func serveCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"admin", "serve"},
		Summary: "(run by abox's admin helper unit) answer one operation request from the web server",
		Long: "The admin helper: abox-admin.socket hands each connection to abox-admin@.service, which runs this as root. It\n" +
			"reads one request line on standard input, runs the operation it names (one of the catalog's: pause, resume, stop,\n" +
			"retry...), answers one line on standard output and ends. Only the web server's unit gets an answer. A streaming\n" +
			"operation (journal.follow) writes its events first, until it ends or its caller goes.",
		Where:  cli.Anywhere,
		NoJSON: true,
		Hidden: true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("admin serve takes no arguments")
		}
		// the web may pause a stream: SIGPIPE handled (not ignored) fails the write and the instance ends cleanly
		signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		c := &conn{cancel: cancel}
		answer := append(serve(ctx, e, c).Line(), '\n')
		if _, err := e.Out.Write(answer); err != nil && !c.gone.Load() {
			if !sys.PeerGone(err) {
				return nil, err
			}
			fmt.Fprintln(e.Err, "admin serve: the caller went before its answer")
		}
		return nil, nil
	})
}

type conn struct {
	cancel context.CancelFunc
	gone   atomic.Bool
}

func (c *conn) watch(in io.Reader) {
	_, _ = io.Copy(io.Discard, in)
	c.gone.Store(true)
	c.cancel()
}

// The journal names the caller and the operation, never an argument.
func serve(ctx context.Context, e *cli.Env, c *conn) ops.Answer {
	if e.OutTTY {
		return ops.Fail("", ops.Refused("standard output is a terminal"))
	}
	if e.PeerUnit == nil {
		return ops.Fail("", ops.Refused("the caller cannot be told"))
	}
	unit, err := e.PeerUnit(e.In)
	if err != nil || !ops.AllowedPeer(unit) {
		fmt.Fprintf(e.Err, "admin serve: refused a request from %q\n", unit)
		return ops.Fail("", ops.Refused("only the web server may ask"))
	}
	line, err := ops.ReadRequest(e.In)
	if err != nil {
		return ops.Fail("", err)
	}
	// the request may carry a secret: the helper's copies are wiped once it has answered
	defer secret.Wipe(line)
	// an extension's op (ID.NAME) is looked up only when the core has none. A CLIOnly op is not the web's: the helper
	// knows no such operation, whatever the web's allow-list holds.
	req, op, login, err := ops.ParseRequest(line, func(name string) (*ops.Op, bool) {
		op, ok := ops.Lookup(name)
		if !ok {
			p, perr := e.BoxPaths(ctx, false)
			if perr != nil {
				return nil, false
			}
			op, ok = ops.LookupIn(e.FS, p)(name)
		}
		if !ok || op.CLIOnly {
			return nil, false
		}
		return op, true
	})
	defer secret.Wipe(req.Args)
	if err != nil {
		return ops.Fail(req.ID, err)
	}
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return ops.Fail(req.ID, err)
	}
	d := ops.WebDeps(ops.Deps{S: e.Session, P: p, Warn: e.Warnf, Env: &e.Env}, req, login)
	fmt.Fprintf(e.Err, "admin serve: %s %s for session %s\n", op.Name, req.ID, req.Actor.Session)
	if op.Stream != nil {
		go c.watch(e.In)
		return ops.HandleStream(ctx, d, op, req, e.Out)
	}
	return ops.Handle(ctx, d, op, req)
}
