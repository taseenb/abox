package extcmd

import (
	"context"
	"flag"
	"fmt"
	"slices"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/render"
)

// `ext remove` and `ext purge`: the extension out of the admin's file, planned, asked and applied; a purge then deletes
// the data it keeps, after a question that names them.

// sayCore: what the core loses when removing id leaves a contract with no provider.
func sayCore(e *cli.Env, v *extflow.View, id string) {
	m := v.Cat[id]
	if inst, ok := v.State[id]; ok {
		m = ext.RecordedOr(inst, m)
	}
	if m == nil {
		return
	}
	var left []string
	for other := range v.Config {
		if other != id {
			left = append(left, other)
		}
	}
	slices.Sort(left)
	for _, line := range ext.CoreLossLines("removing "+id, m, v.Cat, left) {
		fmt.Fprintln(e.Out, render.Line(line))
	}
}

// remove takes id out of the admin's file through ext.remove; verb is the past-tense word. false: declined.
func remove(ctx context.Context, e *cli.Env, v *extflow.View, id, verb string, yes bool) (*ops.ConfigApplied, error) {
	args := func(step, digest string) any { return ops.ExtRemoveArgs{ID: id, Step: step, Digest: digest} }
	var p *ops.Planned
	err := opverb.Waiting(e, "Planning the removal", func() (err error) {
		p, err = planOf(ctx, e, "ext.remove", args)
		return err
	})
	if err != nil {
		return nil, err
	}
	tree := v.OutsideTree(id)
	q := applyQuestion(fmt.Sprintf("nothing was %s. %s did not change", verb, v.File))
	kept := fmt.Sprintf("%s is no longer in %s. Run sudo abox config sync to try again", id, v.File)
	say := opverb.Told(e, !yes).Out
	switch {
	case tree != "" && !v.Holds(id):
		fmt.Fprintf(say, "%s is not installed, but the outside catalog still holds its tree %s\n", id, tree)
		q = asked{Question: "Delete this tree? [y/N] ", Declined: "nothing was deleted"}
	case !v.Config[id]:
		fmt.Fprintf(say, "%s is not in %s, so applying the configuration removes it\n", id, v.File)
		q = applyQuestion(fmt.Sprintf("nothing was %s", verb))
		kept = fmt.Sprintf("%s is still installed. Run sudo abox config sync to try again", id)
	default:
		fmt.Fprintf(say, "removing %s from %s\n", id, v.File)
		if tree != "" {
			fmt.Fprintf(say, "its tree %s, from its outside source, is deleted after the apply\n", tree)
		}
		sayCore(e, v, id) // what the core loses stays in sight
	}
	return applyPlanned(ctx, e, "ext.remove", args, p, yes, q, kept)
}

func removeCommand() *cli.Command {
	type request struct {
		yes bool
	}
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "remove"},
		Args:    "[ID]",
		Summary: "remove an extension, keeping its data",
		Long: "Removes its units, files, packages and credentials. Its data is kept, with a final backup in " +
			"/var/backups/abox/ID, until abox ext purge. It is refused while another extension requires it, or when a " +
			"harness is in use.",
		Examples: []string{
			"sudo abox ext remove mise --yes",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot,
		Remote: cli.RemoteInteractive,
	}, func(fs *flag.FlagSet, r *request) {
		fs.BoolVar(&r.yes, "yes", false, "apply without asking")
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("ext remove takes one extension's id")
		}
		if e.JSON && !r.yes {
			return nil, flow.Usagef("ext remove --json needs --yes, because --json asks no questions")
		}
		id, err := chosen(ctx, e, args, flow.Usagef("ext remove takes one extension's id"), held)
		if err != nil {
			return nil, err
		}
		q, done := e.Quiet()
		res, err := removeOne(ctx, q, id, r.yes)
		return res, done(err)
	})
}

// removeOne takes id out of the configuration (or deletes a tree only the outside catalog keeps) and applies.
func removeOne(ctx context.Context, e *cli.Env, id string, yes bool) (cli.Result, error) {
	v, err := view(ctx, e)
	if err != nil {
		return nil, err
	}
	treeOnly := v.OutsideTree(id) != "" && !v.Holds(id)
	res, err := remove(ctx, e, v, id, "removed", yes)
	switch {
	case err != nil:
		return nil, err
	case res == nil:
		return &Changed{ID: id, Action: "removed"}, nil
	case treeOnly && len(res.Deleted) == 0:
		return nil, fmt.Errorf("%s was installed or added to the configuration again, so nothing was deleted", id)
	}
	return &Changed{ID: id, Action: "removed", Applied: res.Applied, Deleted: res.Deleted}, nil
}

func purgeCommand() *cli.Command {
	type request struct {
		yes bool
	}
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "purge"},
		Args:    "[ID]",
		Summary: "remove an extension and delete its data",
		Long: "Also deletes its data, final backups, pulled images and the credentials kept with its data. " +
			"It asks first. This cannot be undone.",
		Examples: []string{
			"sudo abox ext purge hindsight --yes",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot,
		Remote: cli.RemoteInteractive,
	}, func(fs *flag.FlagSet, r *request) {
		fs.BoolVar(&r.yes, "yes", false, "apply and delete without asking")
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("ext purge takes one extension's id")
		}
		if e.JSON && !r.yes {
			return nil, flow.Usagef("ext purge --json needs --yes, because --json asks no questions")
		}
		id, err := chosen(ctx, e, args, flow.Usagef("ext purge takes one extension's id"), purgeable)
		if err != nil {
			return nil, err
		}
		q, done := e.Quiet()
		res, err := purgeOne(ctx, q, id, r.yes)
		return res, done(err)
	})
}

func purgeOne(ctx context.Context, e *cli.Env, id string, yes bool) (cli.Result, error) {
	v, err := view(ctx, e)
	if err != nil {
		return nil, err
	}
	if v.KeepsNothing(id) {
		return &Changed{ID: id, Action: "purged", Applied: true}, nil
	}
	if _, err := known(v, "purge", id); err != nil {
		return nil, err
	}
	var deleted []string // the outside tree the removal deleted
	if v.Holds(id) {
		res, err := remove(ctx, e, v, id, "purged", yes)
		if err != nil || res == nil || !res.Applied {
			return &Changed{ID: id, Action: "purged"}, err
		}
		deleted = res.Deleted
		if v, err = view(ctx, e); err != nil {
			return nil, err
		}
		if v.KeepsNothing(id) {
			return &Changed{ID: id, Action: "purged", Applied: true, Deleted: deleted}, nil
		}
	}
	res, err := do(ctx, e.Logged(), "ext.purge", ops.ExtPurgeArgs{ID: id})
	if err != nil {
		return nil, err
	}
	if targets := res.(*extflow.Changed).Targets; len(targets) > 0 {
		say := opverb.Told(e, !yes).Out
		fmt.Fprintf(say, "this deletes the data of %s and cannot be undone:\n", id)
		for _, t := range targets {
			fmt.Fprintf(say, "  %s\n", t)
		}
		if !yes {
			if ok, err := ask(e, asked{Question: "Delete this data? [y/N] ", Declined: "nothing was deleted"}); !ok {
				if err != nil {
					return nil, err
				}
				return &Changed{ID: id, Action: "purged"}, nil
			}
		}
	}
	purge := func() (bool, string) {
		res, err = do(ctx, e.Logged(), "ext.purge", ops.ExtPurgeArgs{ID: id, Confirm: id})
		if err != nil {
			return false, id + "'s data were not all deleted"
		}
		return true, "Deleted " + id + "'s data"
	}
	if len(res.(*extflow.Changed).Targets) > 0 {
		e.Step("Deleting "+id+"'s data", purge)
	} else { // nothing to delete: its record goes (the summary says so)
		_ = opverb.Waiting(e, "Deleting "+id+"'s record", func() error { purge(); return err })
	}
	if err != nil {
		return nil, err
	}
	purged := res.(*extflow.Changed)
	purged.Deleted = append(deleted, purged.Deleted...)
	return (*Changed)(purged), nil
}
