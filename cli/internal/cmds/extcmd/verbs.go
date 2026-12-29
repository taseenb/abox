package extcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/render"
)

// The extension verbs are a face of the ext operations: list and status read; add, update, remove and purge plan, show
// the plan, ask (unless --yes) and apply with the plan's digest. Only the admin installs extensions. The verb keeps its
// words, prompts and exits; the operation decides and writes.

// applyStep is the operations' config sync (engine.ApplyLocked when nil); a test seam.
var applyStep func(ctx context.Context, b *apply.Box, source string) error

// do runs an ext operation for the CLI as the sudo user.
func do(ctx context.Context, e *cli.Env, name string, args any) (any, error) {
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return nil, err
	}
	d := ops.CLIDeps(ctx, e.Session, p, e.Warnf)
	d.Env, d.Apply = &e.Env, applyStep
	res, err := ops.Do(ctx, d, ops.Must(name), args)
	return res, cliError(err)
}

// cliError: a usage error exits 2 with usage; an already-said apply error exits 1 (130 after Ctrl-C) silently.
func cliError(err error) error {
	if err == nil {
		return nil
	}
	var usage *extflow.UsageError
	if errors.As(err, &usage) {
		return flow.Usagef("%s", usage.Msg)
	}
	var root *extflow.RootEquivalentError
	if errors.As(err, &root) {
		return rootRefused(root.ID)
	}
	if exit := adminfiles.StepExit(err); exit != nil {
		return exit
	}
	return err
}

// view: the extensions as the caller may read them.
func view(ctx context.Context, e *cli.Env) (*extflow.View, error) {
	_, v, err := envView(ctx, e)
	return v, err
}

func envView(ctx context.Context, e *cli.Env) (extflow.Env, *extflow.View, error) {
	env, err := extflow.NewEnv(ctx, e.Session, e.IsRoot != nil && e.IsRoot())
	if err != nil {
		return env, nil, err
	}
	v, err := extflow.Load(ctx, env)
	return env, v, err
}

func known(v *extflow.View, verb, id string) (*ext.Manifest, error) {
	m, err := v.Known(verb, id)
	return m, cliError(err)
}

func listCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"ext", "list"},
		Summary: "list the extensions: installed, added, available",
		Long:    "abox ext status ID explains the risk level.",
		Examples: []string{
			"abox ext list --json",
		},
		Where:  cli.OnBox,
		Remote: cli.RemotePassthrough,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("ext list takes no arguments")
		}
		res, err := do(ctx, e, "ext.list", ops.NoArgs{})
		if err != nil {
			return nil, err
		}
		l := res.(*ops.ExtList)
		out := &List{Extensions: make([]Entry, 0, len(l.Extensions)), SourceNeedsRoot: l.SourceNeedsRoot}
		for _, x := range l.Extensions {
			out.Extensions = append(out.Extensions, x.Entry)
		}
		return out, nil
	})
}

func statusCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"ext", "status"},
		Args:    "[ID]",
		Summary: "show the installed extensions' health",
		Long: "With ID, it also explains the risk level and a removed extension's kept data. It exits 1 when something " +
			"failed.",
		Examples: []string{
			"abox ext status hindsight",
		},
		Where:     cli.OnBox,
		Remote:    cli.RemotePassthrough,
		SudoOnBox: true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("ext status takes at most one extension's id")
		}
		var id string
		if len(args) == 1 {
			id = args[0]
		}
		var res any
		q, done := e.Quiet()
		err := opverb.Waiting(q, "Checking the extensions", func() (err error) {
			res, err = do(ctx, q.Logged(), "ext.status", ops.ExtIDArgs{ID: id})
			return err
		})
		if err = done(err); err != nil {
			return nil, err
		}
		out := res.(*Status)
		out.One = id != ""
		if out.OK {
			return out, nil
		}
		return nil, printed(e, out)
	})
}

func printed(e *cli.Env, r cli.Result) error {
	if e.JSON {
		data, _ := json.Marshal(r)
		_, _ = e.Out.Write(append(render.EscapeJSON(data), '\n'))
	} else {
		var buf strings.Builder
		r.Human(&buf, e.Render)
		_, _ = io.WriteString(e.Out, buf.String())
	}
	return flow.Exit(1)
}

func quietOut(e *cli.Env) *cli.Env {
	q := *e
	q.Out = e.Err
	return &q
}

type stepArgs = opverb.StepArgs

// planOf runs the plan step; its lines are held back (the apply says them), said only before its error.
func planOf(ctx context.Context, e *cli.Env, name string, args stepArgs) (*ops.Planned, error) {
	return opverb.PlanOf(ctx, e, do, name, args)
}

// asked: an apply's question (default yes) or a deletion's (default no).
type asked = opverb.Asked

func applyQuestion(declined string) asked {
	return asked{Question: "Apply these changes? [Y/n] ", Declined: declined, ByDefault: true}
}

// ask: Ctrl-C says declined on stderr and exits 130; a no says it.
func ask(e *cli.Env, a asked) (bool, error) { return opverb.Ask(e, a) }

// applyPlanned: opverb.ApplyPlanned through the ext operations.
func applyPlanned(ctx context.Context, e *cli.Env, name string, args stepArgs, p *ops.Planned, yes bool, q asked, kept string) (*ops.ConfigApplied, error) {
	return opverb.ApplyPlanned(ctx, e, do, name, args, p, yes, q, kept)
}

// configured: the extensions an apply added to the admin's file (what an add or update required).
func configured(ctx context.Context, e *cli.Env, before *extflow.View, id string) []string {
	after, err := view(ctx, e)
	if err != nil {
		return nil
	}
	var added []string
	for other := range after.Config {
		if other != id && !before.Config[other] {
			added = append(added, other)
		}
	}
	slices.Sort(added)
	return added
}

// Changed is what a verb changed, said in a line and the command that goes on from there; nothing of one not applied
// (the verb said why).
type Changed extflow.Changed

func (c *Changed) Human(w io.Writer, _ *render.Renderer) {
	line, then := "", ""
	switch {
	case !c.Applied:
		return
	case c.Action == "purged" && len(c.Deleted) == 0:
		line = fmt.Sprintf("%s keeps no data on this box, so there is nothing to purge", c.ID)
	case c.Action == "purged", len(c.Deleted) > 0:
		line = fmt.Sprintf("%s %s: deleted %s", c.Action, c.ID, strings.Join(c.Deleted, ", "))
	case len(c.Also) > 0:
		line = fmt.Sprintf("%s %s (with %s)", c.Action, c.ID, strings.Join(c.Also, ", "))
	default:
		line = fmt.Sprintf("%s %s", c.Action, c.ID)
	}
	switch c.Action {
	case "added", "updated", "set":
		then = "Run sudo abox ext status " + c.ID + " to see its health"
		if c.NotConnected != "" {
			then = "It is not connected yet. Run " + c.NotConnected + " to connect it"
		}
	case "removed":
		if len(c.Deleted) == 0 {
			then = "Its data is kept on the box. Run sudo abox ext purge " + c.ID + " to delete it"
		}
	}
	fmt.Fprintln(w, render.Line(line))
	if then != "" {
		fmt.Fprintln(w, render.Line(then))
	}
}

// requiredWith: what adding id brings along (its requirements not yet there).
func requiredWith(v *extflow.View, id string) []string {
	exts := box.NewObject()
	for other := range v.Config {
		exts.Set(other, box.NewObject())
	}
	exts.Set(id, box.NewObject())
	return extflow.RequireIn(exts, v.Cat, id)
}
