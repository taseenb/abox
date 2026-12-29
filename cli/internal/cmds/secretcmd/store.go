// Package secretcmd is `abox secret set|import|list|remove`: a repository's values. A secret is sealed on the box and
// applications see a placeholder; a plain value is readable by the agents. A value reaches the box only on the stdin of
// `abox secret put`, never in an argument, a log or any file but the sealed credential.
package secretcmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

type spec = repoflow.Spec

func parseSpec(text string) (spec, error) { return repoflow.ParseSpec(text) }

func checkSpec(s spec, value secret.Secret, reserved map[string]string) []string {
	return repoflow.CheckSpec(s, value, reserved)
}

// readValue reads the value of slug's *name: on a terminal a form, the name too when it is "" and the value hidden as
// it is typed; on a terminal that cannot draw one, the line prompt; else standard input, as a script pipes it.
func readValue(ctx context.Context, e *cli.Env, slug string, name *string, r *setRequest) (secret.Secret, error) {
	if cli.CanAsk(e) {
		return askValue(ctx, e, slug, name, r)
	}
	if e.InTTY {
		v, err := e.Prompt.Password(fmt.Sprintf("What is the value of %s for %s (not shown)? ", *name, slug))
		if err != nil {
			return secret.Secret{}, promptError(err)
		}
		return v, nil
	}
	v, err := secret.FromReader(e.In, box.MaxSecretValue)
	if errors.Is(err, secret.ErrTooLong) {
		return secret.Secret{}, fmt.Errorf("the value on standard input is longer than %d bytes", box.MaxSecretValue)
	}
	return v, err
}

// askValue asks in one form: the name when *name is "" (checked as set checks it), then the value, shown as • while it
// is typed and as "hidden" once answered.
func askValue(ctx context.Context, e *cli.Env, slug string, name *string, r *setRequest) (secret.Secret, error) {
	var fields []ui.Field
	title := *name + " for " + slug
	if *name == "" {
		title = "A secret for " + slug
		if r.plain {
			title = "A plain value for " + slug
		}
		fields = append(fields, ui.Field{Label: "Name", TextInput: name, Placeholder: "STRIPE_SECRET_KEY",
			Check: func(s string) error { _, err := setSpec(slug, s, r); return err }})
	}
	text := ""
	fields = append(fields, ui.Field{Label: "Value", TextInput: &text, Secret: true, Placeholder: "typed, not shown",
		Check: func(s string) error {
			if p := valueProblem(r.plain, s); p != "" {
				return errors.New(p)
			}
			return nil
		}})
	if err := cli.Form(ctx, e, title, fields...); err != nil {
		return secret.Secret{}, err
	}
	return secret.FromString(text), nil
}

// valueProblem: what is wrong with a typed value, by its class's rule (checkSpec's), never naming the value.
func valueProblem(plain bool, s string) string {
	v := secret.FromString(s)
	defer v.Destroy()
	if plain {
		return box.PlainValueProblem(sys.PlainText(v))
	}
	return v.LineProblem(box.MaxSecretValue)
}

func promptError(err error) error {
	if errors.Is(err, sys.ErrNoInput) {
		return errors.New("no value was given. Pipe it on standard input instead")
	}
	return repoflow.PromptError(err)
}
