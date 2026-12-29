//go:build aboxtesthooks

package testhooks

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
)

// internalProviders answers the provider and model rules for tests/providers.test.sh: exit 0 true, 1 false, another
// code an error. A configuration is read on stdin. One suite's processes share the catalog's answers via
// ABOX_CATALOG_CACHE_KEY.
func internalProviders() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", "providers"},
		Args:    "OP [ARGS...]",
		Summary: "provider and model rules for the test suites",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) == 0 {
			return nil, flow.Usagef("internal providers needs an operation")
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, notAnAnswer(err)
		}
		b := apply.New(ctx, e.Session, p, e.IsRoot != nil && e.IsRoot())
		b.Cat.CacheKey = e.Getenv("ABOX_CATALOG_CACHE_KEY")
		return nil, notAnAnswer(providers(e, b, args[0], args[1:]))
	})
}

func providers(e *cli.Env, b *apply.Box, op string, args []string) error {
	keys := box.Keys{Has: b.Store.Has}
	switch {
	case op == "has-key" && len(args) == 1:
		if keys.HasKey(args[0]) {
			return nil
		}
		return flow.Exit(1)
	case op == "cred-name" && len(args) == 1:
		fmt.Fprint(e.Out, keys.CredName(args[0]))
		return nil
	case op == "model-notes" && len(args) == 1:
		data, err := io.ReadAll(io.LimitReader(e.In, 1<<20))
		if err != nil {
			return err
		}
		if info, err := parseModelInfo(data); err == nil { // nothing is printed for an answer that could not be read
			lines(e, info.Notes(args[0]))
		}
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(e.In, 16<<20))
	if err != nil {
		return err
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		return errors.New("the configuration on standard input is not JSON")
	}
	cfg := box.ConfigFrom(doc)
	if cfg.Harness != "" {
		// the catalog of the configuration given, not of the box's deployed one (a suite's box has none deployed)
		b.UseHarness(cfg.Harness)
	}
	switch {
	case op == "default-id" && len(args) == 0:
		fmt.Fprint(e.Out, cfg.DefaultProviderID())
	case op == "credential-pairs" && len(args) == 0:
		for _, pair := range box.CredentialPairs(cfg, keys, b.P.Credstore) {
			fmt.Fprintf(e.Out, "%s\t%s\n", pair.Name, pair.File)
		}
	case op == "credential-lines" && len(args) == 0:
		fmt.Fprint(e.Out, box.CredentialLines(box.CredentialPairs(cfg, keys, b.P.Credstore)))
	case op == "env-body" && len(args) == 0:
		body, warnings := box.EnvBody(cfg, b.Cat, keys)
		for _, warning := range warnings {
			e.Warnf("%s", warning)
		}
		lines(e, body)
	case op == "model-info" && len(args) == 1:
		_, _ = e.Out.Write(box.LookupModel(cfg, b.Cat, args[0]).JSON())
	case op == "models-configured" && len(args) == 0:
		for _, m := range cfg.ModelsConfigured() {
			fmt.Fprintf(e.Out, "%s\t%s\n", m.Kind, m.Ref)
		}
	default:
		return flow.Usagef("internal providers: unknown operation or arguments: %s %v", op, args)
	}
	return nil
}

func lines(e *cli.Env, list []string) {
	for _, l := range list {
		fmt.Fprintln(e.Out, l)
	}
}

// parseModelInfo reads the ModelInfo fields its notes use (from `abox internal models`).
func parseModelInfo(data []byte) (box.ModelInfo, error) {
	doc, err := box.ParseDoc(data)
	if err != nil {
		return box.ModelInfo{}, err
	}
	var i box.ModelInfo
	if f, ok := box.FieldOf(doc, "found").(bool); ok {
		i.Found = &f
	}
	i.Source, _ = box.FieldOf(doc, "source").(string)
	i.Priced = box.FieldOf(doc, "priced") == true
	if t, ok := box.FieldOf(doc, "tools").(bool); ok {
		i.Tools = &t
	}
	return i, nil
}
