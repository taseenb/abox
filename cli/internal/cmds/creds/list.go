package creds

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/picker"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// ModelCatalog is model list's answer: the harness's catalog, searched and paged by the harness.
type ModelCatalog struct {
	*box.ModelCatalog
}

func (c ModelCatalog) Human(w io.Writer, r *render.Renderer) {
	if len(c.Models) == 0 {
		fmt.Fprintln(w, "no models")
		return
	}
	width := 0
	if r != nil {
		width = r.Width
	}
	_, _ = io.WriteString(w, CatalogTable(c.ModelCatalog).Render(width, plain))
	fmt.Fprintf(w, "%s of %s (the harness's %s catalog, built %s)\n", render.Count(len(c.Models), "model"), render.Count(countProviders(c.Models), "provider"),
		c.Source, c.BuiltAt)
	if c.Next != "" {
		fmt.Fprintln(w, "more models match. Use --all to list every one, or --search X to narrow the list")
	}
}

// CatalogTable: a row per model, as model list prints it: its reference, price per 1M tokens, context window, key
// (sealed, or the harness's sign-in), variants and notes (custom, aliases, the other reference); on a narrow terminal
// the notes go first, then the variants, then the context.
func CatalogTable(c *box.ModelCatalog) ui.Table {
	providers := map[string]box.CatalogProvider{}
	for _, p := range c.Providers {
		providers[p.ID] = p
	}
	t := ui.Table{Columns: []ui.Column{{Title: "MODEL", Flex: true}, {Title: "$ IN/OUT", Right: true}, {Title: "CONTEXT", Priority: 2},
		{Title: "KEY"}, {Title: "VARIANTS", Priority: 3}, {Title: "NOTES", Priority: 4}}}
	for _, m := range c.Models {
		p := providers[m.Provider]
		key := ""
		switch {
		case p.KeySealed:
			key = "sealed"
		case p.SignIn:
			key = "sign-in"
		}
		var notes []string
		if p.Custom {
			notes = append(notes, "custom")
		}
		if len(m.Aliases) > 0 {
			notes = append(notes, "aliases: "+strings.Join(m.Aliases, ", "))
		}
		if len(m.Also) > 0 {
			notes = append(notes, "also: "+strings.Join(m.Also, ", "))
		}
		t.Row(m.Ref, ShortPrice(picker.PriceText(m.Cost)), strings.TrimSuffix(picker.ContextText(m.Context), " context"), key,
			strings.Join(m.Variants, ", "), strings.Join(notes, "; "))
	}
	return t
}

func countProviders(models []box.CatalogModel) int {
	seen := map[string]bool{}
	for _, m := range models {
		seen[m.Provider] = true
	}
	return len(seen)
}

// ListPage: the models model list prints without --all.
const ListPage = 50

type listRequest struct {
	search, provider, harness string
	all                       bool
}

func modelList() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"model", "list"},
		Summary: "list the models the harness knows, with their prices",
		Long:    "With each model's context window, aliases, variants and key.",
		Examples: []string{
			"sudo abox model list --search chat --provider acme",
		},
		Where:    cli.OnBox,
		Needs:    cli.NeedRoot | cli.NeedInstalled,
		Remote:   cli.RemoteDecode,
		Decode:   cli.DecodeAs[ModelCatalog],
		Progress: true,
	}, func(fs *flag.FlagSet, r *listRequest) {
		fs.StringVar(&r.search, "search", "", "only models whose reference, name or alias contains `X`")
		fs.StringVar(&r.provider, "provider", "", "only the models of provider `P`")
		fs.BoolVar(&r.all, "all", false, "every matching model, not only the first "+strconv.Itoa(ListPage))
		harnessFlag(fs, &r.harness)
	}, func(ctx context.Context, e *cli.Env, r *listRequest, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("model list takes no arguments (--search X, --provider P, --all)")
		}
		if r.provider != "" && !box.ValidProviderID(r.provider) {
			return nil, flow.Usagef("'%s' is not a provider id", r.provider)
		}
		harness, err := harnessOf(r.harness)
		if err != nil {
			return nil, err
		}
		a := ops.CatalogArgs{Harness: harness, Query: r.search, Provider: r.provider, Limit: ListPage}
		if r.all {
			a.Limit = 0
		}
		steps := e.Steps()
		asking := steps.Start("Asking the harness for its models")
		res, err := do(ctx, e, "catalog.models", a)
		asking.Stop()
		steps.Close()
		if err != nil {
			return nil, err
		}
		c := res.(*box.ModelCatalog)
		if r.provider != "" && !c.Only(r.provider) {
			return nil, fmt.Errorf("provider %s is not in the harness's catalog", r.provider)
		}
		return ModelCatalog{c}, nil
	})
}

func (c *ModelCatalog) UnmarshalJSON(data []byte) error {
	m, err := box.ParseModelCatalog(data)
	if err != nil {
		return err
	}
	c.ModelCatalog = m
	return nil
}

func (c ModelCatalog) MarshalJSON() ([]byte, error) { return json.Marshal(c.ModelCatalog) }
