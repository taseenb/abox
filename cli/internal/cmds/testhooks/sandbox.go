//go:build aboxtesthooks

package testhooks

import (
	"context"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
)

// internalSandbox prints an extension's sandbox as the engine builds it, for the privileged test on a real systemd: a
// hook's transient unit properties, or abox-ID.service's [Service] lines.
func internalSandbox() *cli.Command {
	const words = "hook|unit ID TREE [data=DIR]... [dump=DIR] [reads=COPY:PATH (a check's)]... [network (a unit's)]"
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", "sandbox"},
		Args:    words,
		Summary: "an extension's hook sandbox or a service's sandbox lines",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) < 3 || (args[0] != "hook" && args[0] != "unit") {
			return nil, flow.Usagef("usage: abox internal sandbox " + words)
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, notAnAnswer(err)
		}
		in, _ := box.LoadInstance(e.FS, p.Instance)
		host, err := apply.New(ctx, e.Session, p, false).SandboxHost(in)
		if err != nil {
			return nil, notAnAnswer(err)
		}
		s := ext.Sandbox{P: p, Tree: args[2], Host: host}
		network := false
		for _, a := range args[3:] {
			switch k, v, _ := strings.Cut(a, "="); k {
			case "network":
				if args[0] != "unit" {
					return nil, flow.Usagef("a hook has no network: usage: abox internal sandbox " + words)
				}
				network = true
			case "data":
				s.DataDirs = append(s.DataDirs, v)
			case "dump":
				s.Dump = v
			case "reads":
				s.Check, s.Reads = true, append(s.Reads, v)
			default:
				return nil, flow.Usagef("usage: abox internal sandbox " + words)
			}
		}
		m := &ext.Manifest{ID: args[1]}
		if args[0] == "unit" {
			fmt.Fprintln(e.Out, "[Service]")
			for _, line := range ext.ServiceSandbox(m, s, "abox-"+m.ID+".service", network) {
				fmt.Fprintln(e.Out, line)
			}
			return nil, nil
		}
		for _, prop := range ext.SandboxProfile(m, s) {
			fmt.Fprintln(e.Out, prop)
		}
		return nil, nil
	})
}
