package prompts

import (
	"context"
	"errors"
	"strings"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// A verb not given its prompt asks for it on a terminal (cli.Need): the box's, which a client's ssh -t makes its own
// terminal. The writing verbs run on the box's end of ssh -t; the reading ones are a decode request when given their
// prompt, and forwarded without the word over ssh -t when a client can ask (cli.CanAsk). Without a terminal each keeps
// its usage error.

func names() string {
	out := make([]string, 0, len(box.Prompts))
	for _, p := range box.Prompts {
		out = append(out, p.Name)
	}
	return strings.Join(out, ", ")
}

func usageOne(verb string) error {
	return flow.Usagef("prompts %s takes one prompt's name: %s", verb, names())
}

// The prompts each verb chooses from, and how the question names them.
type among struct {
	what string
	keep func(w *adminfiles.PromptsWhere, p adminfiles.Item) bool
}

var (
	// anyPrompt: the seven (show, edit)
	anyPrompt = among{"prompt", func(*adminfiles.PromptsWhere, adminfiles.Item) bool { return true }}
	// yours: an override of the admin's (diff, reset, keep)
	yours = among{"prompt of yours", func(_ *adminfiles.PromptsWhere, p adminfiles.Item) bool {
		return p.State != adminfiles.StateDefault
	}}
	// backedUp: a prompt with backups (backups, restore)
	backedUp = among{"prompt with backups", func(w *adminfiles.PromptsWhere, p adminfiles.Item) bool {
		b, err := w.Backups(p.Name)
		return err == nil && len(b) > 0
	}}
)

// one is the prompt of a verb that takes one: args[0], or the one chosen on a terminal (chosen).
func one(ctx context.Context, e *cli.Env, verb string, args []string, a among) (string, error) {
	if len(args) > 1 {
		return "", usageOne(verb)
	}
	return chosen(ctx, e, args, usageOne(verb), a)
}

// chosen is the prompt args[0] names, or the one chosen on a terminal among the box's prompts that a keeps, each with
// its state; without a terminal, usage (the verb's usage error).
func chosen(ctx context.Context, e *cli.Env, args []string, usage error, a among) (string, error) {
	return cli.Need(ctx, e, args, 0, a.what, usage, func() ([]ui.Item, error) {
		w, err := adminfiles.LocatePrompts(ctx, &e.Env)
		if err != nil {
			return nil, err
		}
		l, err := w.List()
		if err != nil {
			return nil, err
		}
		var items []ui.Item
		for _, p := range l.Prompts {
			if a.keep(w, p) {
				items = append(items, ui.Item{Name: p.Name, Note: stateNote(p)})
			}
		}
		return items, nil
	})
}

// stateNote: a prompt's line in a choice: its state, and whether it waits for an apply.
func stateNote(p adminfiles.Item) string {
	if !p.Applied {
		return p.State + " (not applied)"
	}
	return p.State
}

// stamp is the backup of name that args[1] names, or the one chosen on a terminal, newest first, each with its date.
func stamp(ctx context.Context, e *cli.Env, name string, args []string, usage error) (string, error) {
	return cli.Need(ctx, e, args, 1, "backup", usage, func() ([]ui.Item, error) {
		w, err := adminfiles.LocatePrompts(ctx, &e.Env)
		if err != nil {
			return nil, err
		}
		backups, err := w.Backups(name)
		if err != nil {
			return nil, err
		}
		items := make([]ui.Item, 0, len(backups))
		for _, b := range backups {
			items = append(items, ui.Item{Name: b.Stamp, Note: backupNote(b)})
		}
		return items, nil
	})
}

// backupNote: when a backup was kept, its size, and whether the default it was written against is kept with it.
func backupNote(b adminfiles.Backup) string {
	words := []string{render.Bytes(int64(b.Bytes))}
	if t, err := adminfiles.StampTime(b.Stamp); err == nil {
		words = append([]string{t.Format("2006-01-02 15:04 MST")}, words...)
	}
	if b.Base {
		words = append(words, "with its base")
	}
	return strings.Join(words, " · ")
}

// fromClient runs a reading verb on the client's box: given its prompt, a decode request whose answer is shown here;
// without, on this terminal, the verb over ssh -t without the word, so the box asks and answers there; else usage.
func fromClient(ctx context.Context, e *cli.Env, client *remote.Client, verb string, args, flags []string, usage error,
	decode func([]byte) (cli.Result, error)) (cli.Result, error) {
	if len(args) > 1 || len(args) == 0 && !cli.CanAsk(e) {
		return nil, usage
	}
	if client == nil {
		return nil, errors.New("this build cannot reach boxes")
	}
	b, err := client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	req := remote.Request{From: e, Box: b, Verb: []string{"prompts", verb}, Args: append(flags, args...), Mode: remote.ModeDecode}
	if len(args) == 0 {
		req.Mode = remote.ModeInteractive
		_, err := client.Exec(ctx, e.Session, req)
		return nil, flow.WithExitCode(err)
	}
	out, err := client.Exec(ctx, e.Session, req)
	if err != nil {
		return nil, flow.WithExitCode(err)
	}
	return decode(out.Stdout)
}
