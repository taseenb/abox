package creds

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	core "github.com/taseenb/abox/cli/internal/creds"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/picker"
)

// debounce: the pause in the typing before the picker asks the harness.
var debounce = 250 * time.Millisecond

// setHint: the verb that sets a model of harness ("" for the default).
func setHint(harness string) string {
	if harness != "" {
		harness = "--harness " + harness + " "
	}
	return "sudo abox model set " + harness + "default|small|abox|--role ROLE PROVIDER/MODEL[#VARIANT]"
}

// `abox model`: the model view on a terminal, then model set per changed role; without one, list's first page.
func modelPick() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"model"},
		Summary: "choose each role's model and variant on a terminal",
		Long: "Keys: Enter chooses a model and variant, c clears a role, s saves, q quits. Without a terminal, it prints " +
			"the models and how to set one.",
		Examples: []string{
			"abox -b prod model",
		},
		Where:    cli.OnBox,
		Needs:    cli.NeedRoot | cli.NeedInstalled,
		Remote:   cli.RemoteInteractive,
		NoJSON:   true,
		Progress: true,
		ShowsBox: true,
		// from a client: its copy of config.json follows the changes
		PullsConfig: true,
	}, harnessFlag, func(ctx context.Context, e *cli.Env, word *string, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("model takes no arguments (show, set and list are its verbs)")
		}
		harness, err := harnessOf(*word)
		if err != nil {
			return nil, err
		}
		return nil, pickModels(ctx, e, harness)
	})
}

// pickModels is the model view on e's terminal (abox model), each change then written as model set writes it; without a
// terminal, the catalog's first page and how to set a model. harness: the harness's id, "" for the default.
func pickModels(ctx context.Context, e *cli.Env, harness string) error {
	quiet := silent(e)
	ask := func(ctx context.Context, q box.CatalogQuery) (*box.ModelCatalog, error) {
		res, err := do(ctx, quiet, "catalog.models", ops.CatalogArgs{Harness: harness, Query: q.Query, Provider: q.Provider,
			Limit: q.Limit, Cursor: q.Cursor})
		if err != nil {
			return nil, err
		}
		return res.(*box.ModelCatalog), nil
	}
	if !cli.CanAsk(e) { // where no choice is asked: the first page, and the verb that sets a model
		c, err := ask(ctx, box.CatalogQuery{Limit: ListPage})
		if err != nil {
			return err
		}
		ModelCatalog{c}.Human(e.Out, e.Render)
		fmt.Fprintf(e.Out, "There is no terminal for the picker. Run %s to set a model\n", setHint(harness))
		return nil
	}
	res, err := do(ctx, quiet, "model.show", ops.ModelShowArgs{Harness: harness})
	if err != nil {
		return err
	}
	show := res.(*core.ModelShow)
	choices, err := picker.Run(ctx, e.AskTerm(), picker.Options{Roles: PickerRoles(show), Ask: ask, Box: boxName(e),
		Harness: show.Harness, Debounce: debounce})
	if err != nil {
		return cli.Cancelled(err)
	}
	return write(ctx, e, harness, choices)
}

// write writes each change as model set does, in the roles' order: a line per change and one for its apply (-v: the
// details); it stops at the first that fails.
func write(ctx context.Context, e *cli.Env, harness string, choices []picker.Choice) error {
	if len(choices) == 0 {
		fmt.Fprintln(e.Out, "Nothing changed.")
		return nil
	}
	for _, c := range choices {
		a := SetArgs(c)
		a.Harness = harness
		if _, err := set(ctx, e, a); err != nil {
			return fmt.Errorf("%s: %w. The roles before it were saved", c.Role, err)
		}
	}
	return nil
}

// boxName: the box the view is for: the client's name for it (abox -b NAME, or its default box: --client-box), else,
// run on the box itself, this machine's host name.
func boxName(e *cli.Env) string {
	if e.ClientBox != "" {
		return e.ClientBox
	}
	if name, err := os.Hostname(); err == nil {
		return name
	}
	return ""
}

// PickerRoles: the view's roles from model show's answer, in model set's order, each with its model's price and key.
func PickerRoles(s *core.ModelShow) []picker.Role {
	now := map[string]core.Model{}
	for _, m := range s.Models {
		now[m.Kind] = m
	}
	role := func(name, kind string, clear bool) picker.Role {
		m, ok := now[kind]
		if !ok {
			return picker.Role{Name: name, Clear: clear}
		}
		return picker.Role{Name: name, Current: m.Ref, Clear: clear, Price: ShortPrice(m.Price), Key: picker.KeyWord(m.Sealed, m.SignIn)}
	}
	roles := []picker.Role{role("default", "default", false), role("small", "small", true), role("abox", "abox", true)}
	for _, r := range box.Roles {
		roles = append(roles, role(r, core.RoleKind(r), true))
	}
	return roles
}

func SetArgs(c picker.Choice) ops.ModelSetArgs {
	a := ops.ModelSetArgs{Target: c.Role, Ref: c.Ref, Clear: c.Clear}
	if c.Role != "default" && c.Role != "small" && c.Role != "abox" {
		a.Target, a.Role = "role", c.Role
	}
	return a
}
