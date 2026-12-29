//go:build aboxtesthooks

package testhooks

import (
	"context"
	"fmt"
	"os/user"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The wall's units of no harness, for the privileged suite without a box: the workspace helper's sandbox and the
// agents' user manager's drop-in, rendered from the repository REPO (its systemd/ and extensions/) for ACCOUNT as the
// agents' account, the other paths a box's defaults.

// wallBox: a box's default paths with the tree at repo, and account as the agents'.
func wallBox(repo, name string) (box.Paths, box.AgentAccount, error) {
	p, err := box.PathsFromEnv(func(string) string { return "" }, nil)
	if err != nil {
		return box.Paths{}, box.AgentAccount{}, err
	}
	p.Tree = repo
	u, err := user.Lookup(name)
	if err != nil {
		return box.Paths{}, box.AgentAccount{}, err
	}
	g, err := user.LookupGroupId(u.Gid)
	if err != nil {
		return box.Paths{}, box.AgentAccount{}, err
	}
	return p, box.AgentAccount{User: u.Username, Group: g.Name, UID: u.Uid, Home: u.HomeDir}, nil
}

// internalHelperSandbox prints the workspace helper's account and sandbox lines as the core renders its unit (the
// harness's keys, harnessSandboxKeys), one property a line; a line left with no path ("-" alone) is left out.
func internalHelperSandbox() *cli.Command {
	const words = "REPO ACCOUNT"
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", "helper-sandbox"},
		Args:    words,
		Summary: "the workspace helper's account and sandbox lines",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 2 {
			return nil, flow.Usagef("usage: abox internal helper-sandbox " + words)
		}
		p, a, err := wallBox(args[0], args[1])
		if err != nil {
			return nil, notAnAnswer(err)
		}
		files := sys.OSFS{NoSync: true}
		data, err := files.ReadFile(filepath.Join(args[0], "systemd", box.WorkspaceServiceUnit))
		if err != nil {
			return nil, notAnAnswer(err)
		}
		v := box.UnitValuesOf(p)
		v.Agent = a
		v.HarnessWall = apply.HarnessWall(files, p, a.Home)
		for _, line := range strings.Split(box.RenderUnit(string(data), v), "\n") {
			_, value, _ := strings.Cut(line, "=")
			if value == "-" || !slices.ContainsFunc(harnessSandboxKeys, func(k string) bool { return strings.HasPrefix(line, k) }) {
				continue
			}
			fmt.Fprintln(e.Out, line)
		}
		return nil, nil
	})
}

// internalUserWall prints the agents' user manager's drop-in (apply.UserWall) for ACCOUNT.
func internalUserWall() *cli.Command {
	const words = "REPO ACCOUNT"
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", "user-wall"},
		Args:    words,
		Summary: "the agents' user manager's drop-in",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 2 {
			return nil, flow.Usagef("usage: abox internal user-wall " + words)
		}
		p, a, err := wallBox(args[0], args[1])
		if err != nil {
			return nil, notAnAnswer(err)
		}
		_, _ = e.Out.Write(apply.UserWall(sys.OSFS{NoSync: true}, p, a.Home, a.UID))
		return nil, nil
	})
}

// internalAsAgentsWalled runs CMD as ACCOUNT, the agents', as the core runs a plugin's import of FILE
// (apply.Box.AsAgentsWalled in apply.Box.ImportGroup behind apply.Box.ImportWall), the paths a box's with the tree at REPO: the command's output,
// then "exit N".
func internalAsAgentsWalled() *cli.Command {
	const words = "REPO ACCOUNT FILE CMD..."
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", "as-agents-walled"},
		Args:    words,
		Summary: "run a command as a plugin's import runs",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) < 4 {
			return nil, flow.Usagef("usage: abox internal as-agents-walled " + words)
		}
		p, _, err := wallBox(args[0], args[1])
		if err != nil {
			return nil, notAnAnswer(err)
		}
		getenv := func(k string) string {
			if k == box.AgentUserEnv {
				return args[1]
			}
			return ""
		}
		s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: sys.OSRunner{}, Getenv: getenv, Out: e.Out, Err: e.Err}
		b := apply.New(ctx, s, p, true)
		res, err := b.AsAgentsWalled(apply.PluginImportTimeout, b.ImportGroup(args[2]), func() []string { return b.ImportWall(args[2]) }, e.Out, e.Err, args[3:]...)
		if err != nil {
			return nil, notAnAnswer(err)
		}
		fmt.Fprintf(e.Out, "exit %d\n", res.ExitCode)
		return nil, nil
	})
}
