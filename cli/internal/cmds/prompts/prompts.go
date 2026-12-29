// Package prompts is `abox prompts list|show|diff|backups|edit|reset|keep|restore`: the admin's overrides in
// ~/.abox/prompts/. Each write shows `config sync`'s plan, asks, applies as one step (its log the details: -v shows it,
// a failure prints it), and audits the name and line counts, never the text.
package prompts

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

func Register(reg *cli.Registry, client *remote.Client) {
	reg.Add(listCommand(), showCommand(client), diffCommand(client), backupsCommand(client),
		editCommand(), resetCommand(), keepCommand(), restoreCommand())
}

func listCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"prompts", "list"},
		Summary: "list the prompts and which are yours",
		Long:    "A state of \"default changed\" means a release changed abox's default since you wrote yours.",
		Examples: []string{
			"abox prompts list",
		},
		Where:  cli.OnBox,
		Remote: cli.RemoteDecode,
		Decode: cli.DecodeAs[*adminfiles.ListPrompts],
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("prompts list takes no arguments")
		}
		w, err := adminfiles.LocatePrompts(ctx, &e.Env)
		if err != nil {
			return nil, err
		}
		return w.List()
	})
}

type showRequest struct{ def, base bool }

func (r *showRequest) words() []string {
	var out []string
	if r.def {
		out = append(out, "--default")
	}
	if r.base {
		out = append(out, "--base")
	}
	return out
}

func showCommand(client *remote.Client) *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"prompts", "show"},
		Args:    "[NAME]",
		Summary: "print your prompt's text, or abox's default when you have none",
		Examples: []string{
			"abox prompts show agent/lead --default",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(fs *flag.FlagSet, r *showRequest) {
		fs.BoolVar(&r.def, "default", false, "print abox's current default")
		fs.BoolVar(&r.base, "base", false, "print the default your copy was written against")
	}, func(ctx context.Context, e *cli.Env, r *showRequest, args []string) (cli.Result, error) {
		which := adminfiles.ShowInForce
		switch {
		case r.def && r.base:
			return nil, flow.Usagef("prompts show takes --default or --base, not both")
		case r.def:
			which = adminfiles.ShowDefault
		case r.base:
			which = adminfiles.ShowBase
		}
		if e.BoxName != "" {
			return fromClient(ctx, e, client, "show", args, r.words(), usageOne("show"), cli.DecodeAs[*adminfiles.Shown])
		}
		name, err := one(ctx, e, "show", args, anyPrompt)
		if err != nil {
			return nil, err
		}
		w, err := adminfiles.LocatePrompts(ctx, &e.Env)
		if err != nil {
			return nil, err
		}
		return w.Show(name, which)
	})
}

type diffRequest struct{ change bool }

func diffCommand(client *remote.Client) *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"prompts", "diff"},
		Args:    "[NAME]",
		Summary: "diff your prompt against abox's default",
		Examples: []string{
			"abox prompts diff agent/lead --change",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(fs *flag.FlagSet, r *diffRequest) {
		fs.BoolVar(&r.change, "change", false, "show what abox's default changed since you wrote yours")
	}, func(ctx context.Context, e *cli.Env, r *diffRequest, args []string) (cli.Result, error) {
		if e.BoxName != "" {
			var flags []string
			if r.change {
				flags = []string{"--change"}
			}
			return fromClient(ctx, e, client, "diff", args, flags, usageOne("diff"), cli.DecodeAs[*adminfiles.Diffed])
		}
		name, err := one(ctx, e, "diff", args, yours)
		if err != nil {
			return nil, err
		}
		w, err := adminfiles.LocatePrompts(ctx, &e.Env)
		if err != nil {
			return nil, err
		}
		return w.Diff(name, r.change)
	})
}

func backupsCommand(client *remote.Client) *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"prompts", "backups"},
		Args:    "[NAME]",
		Summary: "list the backups of a prompt of yours",
		Long: "Every change backs up your copy first, in ~/.abox/backups/prompts/ (the newest 10 per prompt). abox " +
			"prompts restore puts one back.",
		Examples: []string{
			"abox prompts backups run/build",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if e.BoxName != "" {
			return fromClient(ctx, e, client, "backups", args, nil, usageOne("backups"), cli.DecodeAs[*adminfiles.BackupList])
		}
		name, err := one(ctx, e, "backups", args, backedUp)
		if err != nil {
			return nil, err
		}
		w, err := adminfiles.LocatePrompts(ctx, &e.Env)
		if err != nil {
			return nil, err
		}
		return w.BackupsOf(name)
	})
}

func editCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"prompts", "edit"},
		Args:    "[NAME]",
		Summary: "edit a prompt, check it, then apply",
		Long:    "Opens your copy, or abox's default, in your editor, then applies it after asking.",
		Examples: []string{
			"abox prompts edit run/build",
		},
		Where:        cli.OnBox,
		Needs:        cli.NeedRoot,
		Remote:       cli.RemoteInteractive,
		TerminalOnly: "It opens an editor. Run it from a terminal, without --json or ABOX_NON_INTERACTIVE=1",
		NoJSON:       true,
	}, func(fs *flag.FlagSet, r *yesRequest) {
		fs.BoolVar(&r.yes, "yes", false, yesUsage)
	}, func(ctx context.Context, e *cli.Env, r *yesRequest, args []string) (cli.Result, error) {
		name, err := one(ctx, e, "edit", args, anyPrompt)
		if err != nil {
			return nil, err
		}
		return quiet(e, func(q *cli.Env) (cli.Result, error) { return edit(ctx, q, name, r.yes) })
	})
}

func edit(ctx context.Context, e *cli.Env, name string, yes bool) (cli.Result, error) {
	// Ctrl-C belongs to the editor while it runs, and the questions read it themselves (adminfiles.Run)
	ctx = context.WithoutCancel(ctx)
	w, err := adminfiles.LocatePrompts(ctx, &e.Env)
	if err != nil {
		return nil, err
	}
	t, err := w.Texts(name)
	if err != nil {
		return nil, err
	}
	name = t.Prompt.Name
	held, err := w.Hold(ctx, name, adminfiles.Holder{})
	if err != nil {
		return nil, err
	}
	defer held.Release()
	draft := adminfiles.DraftPath(w.Admin.Home, name)
	kept := func() string {
		return fmt.Sprintf("Your text is kept in %s. Run sudo abox prompts edit %s to open it again", draft, name)
	}
	start := t.InForce()
	old, err := w.ReadDraft(name)
	if err != nil {
		return nil, err
	}
	if old != nil {
		answer, err := e.Prompt.Ask(fmt.Sprintf("Your text of %s that was not applied is in %s. Reopen it, or start again from %s as it is? [R/s] ",
			name, draft, name))
		if err != nil {
			if errors.Is(err, sys.ErrInterrupted) {
				return nil, flow.Exit(130)
			}
			return nil, err
		}
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "s" && a != "start" {
			start = old
		}
	}
	if err := held.Write(draft, start, 0o600); err != nil {
		return nil, fmt.Errorf("could not write %s: %w", draft, err)
	}
	ed := &adminfiles.Flow{Env: &e.Env, Admin: w.Admin}
	for {
		if err := ed.EditFile(ctx, draft); err != nil {
			return nil, err
		}
		text, err := w.ReadDraft(name)
		if err != nil {
			return nil, err
		}
		if text == nil {
			return nil, fmt.Errorf("%s was deleted, so nothing was changed", draft)
		}
		x, err := t.Edit(text)
		if already := (*adminfiles.Already)(nil); errors.As(err, &already) {
			_ = held.Remove(draft)
			return cli.Say("%s", already.Words), nil
		}
		applied, err := run(ctx, e, w, held, write{x: x, audit: "prompts.edit", yes: yes})
		switch {
		case errors.Is(err, errNotValid):
			answer, aerr := e.Prompt.Ask("Edit the text again or discard your changes? [E/d] ")
			if aerr != nil {
				fmt.Fprintf(e.Err, "abox: the change was not applied. %s\n", kept())
				if errors.Is(aerr, sys.ErrInterrupted) {
					return nil, flow.Exit(130)
				}
				return nil, aerr
			}
			if a := strings.ToLower(strings.TrimSpace(answer)); a == "d" || a == "discard" {
				_ = held.Remove(draft)
				return cli.Say("discarded: %s is as it was", name), nil
			}
			continue
		case err != nil:
			fmt.Fprintf(e.Err, "abox: the change was not applied. %s\n", kept())
			return nil, err
		case !applied:
			return cli.Say("the change was not applied. %s", kept()), nil
		}
		_ = held.Remove(draft)
		return cli.Say("%s is yours: applied", name), nil
	}
}

func resetCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"prompts", "reset"},
		Args:    "[NAME]",
		Summary: "reset a prompt to abox's default, then apply",
		Long:    "Removes your copy after a backup, then applies after asking.",
		Examples: []string{
			"abox prompts reset agent/reviewer --yes",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot,
		Remote: cli.RemoteInteractive,
		NoJSON: true,
	}, func(fs *flag.FlagSet, r *yesRequest) {
		fs.BoolVar(&r.yes, "yes", false, yesUsage)
	}, func(ctx context.Context, e *cli.Env, r *yesRequest, args []string) (cli.Result, error) {
		name, err := one(ctx, e, "reset", args, yours)
		if err != nil {
			return nil, err
		}
		return quiet(e, func(q *cli.Env) (cli.Result, error) {
			w, t, err := texts(ctx, q, name)
			if err != nil {
				return nil, err
			}
			name = t.Prompt.Name
			x, err := t.Reset()
			if err != nil {
				return already(err)
			}
			applied, err := run(ctx, q, w, nil, write{x: x, audit: "prompts.reset", yes: r.yes})
			return said(applied, err, "%s is abox's default again. Yours is kept as a backup. Run sudo abox prompts backups %s to see it", name, name)
		})
	})
}

// texts: the prompts' place and name's texts.
func texts(ctx context.Context, e *cli.Env, name string) (*adminfiles.PromptsWhere, *adminfiles.Texts, error) {
	w, err := adminfiles.LocatePrompts(ctx, &e.Env)
	if err != nil {
		return nil, nil, err
	}
	t, err := w.Texts(name)
	return w, t, err
}

func keepCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"prompts", "keep"},
		Args:    "[NAME]",
		Summary: "keep your prompt, written against abox's current default",
		Long:    "Its text is not changed.",
		Examples: []string{
			"abox prompts keep agent/lead",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot,
		Remote: cli.RemoteInteractive,
		NoJSON: true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		name, err := one(ctx, e, "keep", args, yours)
		if err != nil {
			return nil, err
		}
		return quiet(e, func(q *cli.Env) (cli.Result, error) {
			w, t, err := texts(ctx, q, name)
			if err != nil {
				return nil, err
			}
			name = t.Prompt.Name
			x, err := t.Keep()
			if err != nil {
				return already(err)
			}
			applied, err := run(ctx, q, w, nil, write{x: x, audit: "prompts.keep", yes: true})
			return said(applied, err, "%s is yours, written against abox's current default", name)
		})
	})
}

func restoreCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"prompts", "restore"},
		Args:    "[NAME] [STAMP]",
		Summary: "restore a backup of your prompt, then apply",
		Long:    "Backs up the current prompt, puts backup STAMP back in ~/.abox/prompts/, and applies after asking.",
		Examples: []string{
			"abox prompts restore run/build 20261119T213000.000Z",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot,
		Remote: cli.RemoteInteractive,
		NoJSON: true,
	}, func(fs *flag.FlagSet, r *yesRequest) {
		fs.BoolVar(&r.yes, "yes", false, yesUsage)
	}, func(ctx context.Context, e *cli.Env, r *yesRequest, args []string) (cli.Result, error) {
		usage := flow.Usagef("prompts restore takes a prompt's name and a backup's stamp. Run sudo abox prompts backups NAME to list the stamps")
		if len(args) > 2 {
			return nil, usage
		}
		name, err := chosen(ctx, e, args, usage, backedUp)
		if err != nil {
			return nil, err
		}
		at, err := stamp(ctx, e, name, args, usage)
		if err != nil {
			return nil, err
		}
		return quiet(e, func(q *cli.Env) (cli.Result, error) {
			w, t, err := texts(ctx, q, name)
			if err != nil {
				return nil, err
			}
			name = t.Prompt.Name
			x, err := w.Restore(t, at)
			if err != nil {
				return nil, err
			}
			applied, err := run(ctx, q, w, nil, write{x: x, audit: "prompts.restore", args: map[string]any{"stamp": at}, yes: r.yes})
			return said(applied, err, "%s is the backup %s again", name, at)
		})
	})
}
