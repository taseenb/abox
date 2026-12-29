package creds

import (
	"context"
	"flag"
	"io"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	core "github.com/taseenb/abox/cli/internal/creds"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
)

// The model verbs: model show and model set (model list is list.go's, the model view pick.go's).

// harnessFlag: --harness ID, the harness a model verb acts on; without it, the default harness.
func harnessFlag(fs *flag.FlagSet, to *string) {
	fs.StringVar(to, "harness", "", "the harness `ID` or alias")
}

// harnessOf: --harness's word as its harness's id, an alias read as its harness; "" stays "". A word that names no
// harness is a usage error.
func harnessOf(word string) (string, error) {
	if word == "" {
		return "", nil
	}
	id, known := box.HarnessWord(word)
	if !known {
		return "", flow.Usagef("--harness is one of %s", strings.Join(box.HarnessIDs(), ", "))
	}
	return id, nil
}

type showRequest struct {
	harness string
	all     bool
}

func modelShow() *cli.Command {
	return cli.Define(cli.Spec{
		Path:     []string{"model", "show"},
		Summary:  "show each role's model, its key, price and variants",
		Examples: []string{"abox -b prod model show --all --json"},
		Where:    cli.OnBox,
		Remote:   cli.RemotePassthrough,
	}, func(fs *flag.FlagSet, r *showRequest) {
		harnessFlag(fs, &r.harness)
		fs.BoolVar(&r.all, "all", false, "every installed harness's models")
	}, func(ctx context.Context, e *cli.Env, r *showRequest, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("model show takes no arguments")
		}
		if r.all && r.harness != "" {
			return nil, flow.Usagef("model show takes --all or --harness, not both")
		}
		if r.all {
			return showAll(ctx, e)
		}
		harness, err := harnessOf(r.harness)
		if err != nil {
			return nil, err
		}
		res, err := do(ctx, e, "model.show", ops.ModelShowArgs{Harness: harness})
		if err != nil {
			return nil, err
		}
		return ModelShow{res.(*core.ModelShow)}, nil
	})
}

// showAll: model show of each installed harness, by id, the names' order (none first by rank); with none, the box's one
// answer.
func showAll(ctx context.Context, e *cli.Env) (cli.Result, error) {
	res, err := do(ctx, e, "harness.show", ops.NoArgs{})
	if err != nil {
		return nil, err
	}
	h := res.(*ops.HarnessShow)
	var ids []string
	for _, x := range h.Harnesses {
		if x.Installed {
			ids = append(ids, x.ID)
		}
	}
	slices.Sort(ids)
	if len(ids) == 0 {
		ids = []string{""}
	}
	loud := h.Default // the box's own warnings (its no-model line) are said once, with the default's answer
	if !slices.Contains(ids, loud) {
		loud = ids[0]
	}
	all := ModelShowAll{Harnesses: []ModelShow{}}
	for _, id := range ids {
		asked := e
		if id != loud {
			quiet := *e
			quiet.Err, quiet.TermErr = io.Discard, io.Discard
			asked = &quiet
		}
		res, err := do(ctx, asked, "model.show", ops.ModelShowArgs{Harness: id})
		if err != nil {
			return nil, err
		}
		all.Harnesses = append(all.Harnesses, ModelShow{res.(*core.ModelShow)})
	}
	return all, nil
}

type modelRequest struct {
	harness    string
	clear      bool
	role       string
	secretFile string
	noTest     bool
}

func modelSet() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"model", "set"},
		Args:    "[default|small|abox] [PROVIDER/MODEL[#VARIANT]]",
		Summary: "choose a model, asking for its key if needed",
		Long: "Checks the model against the harness's catalog, then applies it, asking for the provider's key when it has " +
			"none. The abox role's model answers abox ask.",
		Examples: []string{
			"sudo abox model set small acme/acme-mini#low",
		},
		Where:         cli.OnBox,
		Needs:         cli.NeedRoot | cli.NeedInstalled,
		Remote:        cli.RemoteInteractive,
		ClientSecrets: []cli.SecretFlag{{Name: "secret-file"}},
		Progress:      true,
		// from a client: its copy of config.json follows the change
		PullsConfig: true,
	}, func(fs *flag.FlagSet, r *modelRequest) {
		fs.BoolVar(&r.clear, "clear", false, "reset the small, abox or role model to the default")
		fs.StringVar(&r.role, "role", "", "set one role's model (`ROLE`: triage, lead, builder, reviewer, explorer)")
		fs.StringVar(&r.secretFile, "secret-file", "", "read a missing key from `PATH` (provider_<id>=KEY; - for standard input)")
		fs.BoolVar(&r.noTest, "no-test", false, "do not test the key and the model")
		harnessFlag(fs, &r.harness)
	}, func(ctx context.Context, e *cli.Env, r *modelRequest, args []string) (cli.Result, error) {
		a, err := ops.ModelSetFrom(r.harness, r.role, r.clear, args)
		if err != nil {
			return nil, err
		}
		a.SecretFile, a.NoTest = r.secretFile, r.noTest
		res, err := set(ctx, e, a)
		if err != nil {
			return nil, err
		}
		return written{res}, nil
	})
}
