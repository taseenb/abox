//go:build aboxtesthooks

package testhooks

import (
	"context"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
)

// internalApply is `abox internal apply -- OP [ARGS...]`; exit 2 with the reason when it cannot work.
func internalApply() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", "apply"},
		Args:    "OP [ARGS...]",
		Summary: "the apply steps for the test suites",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) == 0 {
			return nil, flow.Usagef("internal apply needs an operation")
		}
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, failed(err)
		}
		b := apply.New(ctx, e.Session, p, e.IsRoot != nil && e.IsRoot())
		b.ProbeProgram = e.ProbeProgram(p)
		b.Cat.CacheKey = e.Getenv("ABOX_CATALOG_CACHE_KEY")
		return nil, failed(runApply(b, args[0], args[1:]))
	})
}

func runApply(b *apply.Box, op string, args []string) error {
	switch {
	case op == "render-unit" && len(args) == 1:
		body, err := b.RenderUnit(args[0])
		if err != nil {
			return err
		}
		_, err = b.S.Out.Write(body)
		return err
	case op == "harness-files" && len(args) == 1:
		return b.ConvergeHarnessFiles(args[0])
	case op == "ensure-dir" && len(args) == 4:
		return b.EnsureHomeDir(args[3], args[0], args[1], args[2])
	case op == "manifest" && len(args) == 1 && args[0] == "phase2":
		return b.ManifestInstall(true)
	}
	return flow.Usagef("internal apply: unknown operation or arguments: %s %v", op, args)
}

// failed is notAnAnswer, but an already-said step fails with 1 (130 after Ctrl-C) silently.
func failed(err error) error {
	if exit := adminfiles.StepExit(err); exit != nil {
		return exit
	}
	return notAnAnswer(err)
}
