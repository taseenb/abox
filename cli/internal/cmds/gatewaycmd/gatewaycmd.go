// Package gatewaycmd is the hidden `abox gateway serve`, run by abox-gateway.service.
package gatewaycmd

import (
	"context"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/gateway"
	"github.com/taseenb/abox/cli/internal/sys"
)

func Register(reg *cli.Registry) {
	reg.Add(serveCommand())
}

// serveCommand is `abox gateway serve`: the account and the secret from the unit, the repositories from the
// deployed configuration.
func serveCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"gateway", "serve"},
		Summary: "(run by " + box.GatewayUnit + ") serve the git gateway on 127.0.0.1",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("gateway serve takes no arguments")
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		cfg, err := gateway.Load(e.FS, p, e.Getenv, e.Err)
		if err != nil {
			return nil, err
		}
		// a missing repo host's words name the catalog's (sys sits below it): This box has no repo host. Run ...
		cfg.Host = gateway.BoxHost(func() (*sys.RepoHost, error) { return apply.RepoHostOf(e.FS, p) })
		cfg.Names = func(ctx context.Context) (string, string) {
			h, err := sys.RepoHostOf(e.FS, p.Root)
			if err != nil {
				return "", ""
			}
			change := ""
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if health, err := h.Health(ctx); err == nil && health.Words != nil {
				change = health.Words.Change
			}
			return apply.HostTitle(e.FS, p, h.Provider), change
		}
		return nil, gateway.Run(ctx, cfg)
	})
}
