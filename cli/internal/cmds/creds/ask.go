package creds

import (
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

// A verb not given its provider, credential or extension asks for it on a terminal (cli.Need): the box's own, which a
// client's ssh -t makes its own (the verbs are RemoteInteractive, their word in brackets). Without a terminal each keeps
// its usage error; a test verb with no word tests every one, as it does without a terminal.

// silent is e for a question the pick asks the box first: no line of its own (the world's no-model warning).
func silent(e *cli.Env) *cli.Env {
	q := *e
	q.Out, q.Err = io.Discard, io.Discard
	return &q
}

// providers: the providers provider list shows that keep, each with its key's state and what uses it.
func providers(ctx context.Context, e *cli.Env, keep func(ops.ProviderEntry) bool) func() ([]ui.Item, error) {
	return func() ([]ui.Item, error) {
		res, err := do(ctx, silent(e), "provider.list", ops.NoArgs{})
		if err != nil {
			return nil, err
		}
		var items []ui.Item
		for _, p := range res.(*ops.ProviderView).Providers {
			if !keep(p) {
				continue
			}
			state := "no key"
			switch {
			case p.Sealed:
				state = "key sealed"
			case p.SignIn:
				state = "the harness's sign-in"
			}
			if len(p.Users) > 0 {
				state += " · " + strings.Join(p.Users, ", ")
			}
			items = append(items, ui.Item{Name: p.ID, Note: render.Line(state)})
		}
		return items, nil
	}
}

func anyProvider(ops.ProviderEntry) bool      { return true }
func sealedProvider(p ops.ProviderEntry) bool { return p.Sealed }

// credentials: the credentials the installed extensions declare, each with its owner and whether it is sealed.
func credentials(ctx context.Context, e *cli.Env) func() ([]ui.Item, error) {
	return func() ([]ui.Item, error) {
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		owners, err := engine.CredentialOwners(e.FS, p)
		if err != nil {
			return nil, err
		}
		var items []ui.Item
		for _, name := range slices.Sorted(maps.Keys(owners)) {
			state := "not sealed"
			if e.HasCred(p, name) {
				state = "sealed"
			}
			items = append(items, ui.Item{Name: name, Note: render.Line("extension " + owners[name] + "'s · " + state)})
		}
		return items, nil
	}
}

// tested: the installed extensions that declare an op named test, each with its name.
func tested(ctx context.Context, e *cli.Env) func() ([]ui.Item, error) {
	return func() ([]ui.Item, error) {
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		var items []ui.Item
		for _, id := range ops.TestedExtensions(e.FS, p) {
			note := ""
			if m := ops.InstalledManifest(e.FS, p, id); m != nil {
				note = render.Line(m.Name)
			}
			items = append(items, ui.Item{Name: id, Note: note})
		}
		return items, nil
	}
}

// oneOrEvery is a test verb's word: args[0]; else, on a terminal, every one (the first choice, every's words) or one
// of items; else "" (every one).
func oneOrEvery(ctx context.Context, e *cli.Env, args []string, what string, every ui.Item, items func() ([]ui.Item, error)) (string, error) {
	if len(args) > 0 {
		return args[0], nil
	}
	if !cli.CanAsk(e) {
		return "", nil
	}
	list, err := items()
	if err != nil || len(list) == 0 {
		return "", err
	}
	all := append([]ui.Item{every}, list...)
	i, err := cli.Select(ctx, e, "Which "+what+"?", all)
	if err != nil || i == 0 {
		return "", err
	}
	return all[i].Name, nil
}

// keyPrompt asks a hidden value as a masked line of a form on e's terminal (title, label); where no form asks (no
// terminal, --json) it is the session's own hidden prompt, and a value given in a file or on standard input is never
// asked. The line becomes a secret.Secret at once.
type keyPrompt struct {
	sys.Prompter
	ctx          context.Context
	e            *cli.Env
	title, label string
}

func (k keyPrompt) Password(question string) (secret.Secret, error) {
	if !cli.CanAsk(k.e) {
		return k.Prompter.Password(question)
	}
	var text string
	err := cli.Form(k.ctx, k.e, k.title, ui.Field{Label: k.label, TextInput: &text, Secret: true, Check: func(s string) error {
		if strings.TrimSpace(s) == "" {
			return errors.New("type the value, or Esc to stop")
		}
		return nil
	}})
	if err != nil {
		if errors.Is(err, ui.ErrCancelled) {
			return secret.Secret{}, sys.ErrInterrupted
		}
		return secret.Secret{}, err
	}
	b := []byte(text)
	s := secret.New(b)
	secret.Wipe(b)
	return s, nil
}

// asking is e with its hidden prompt asked as keyPrompt asks it.
func asking(ctx context.Context, e *cli.Env, title, label string) *cli.Env {
	c := *e
	c.Prompt = keyPrompt{Prompter: e.Prompt, ctx: ctx, e: e, title: title, label: label}
	return &c
}
