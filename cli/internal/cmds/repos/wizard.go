package repos

import (
	"context"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// The box's side of the `repos add` wizard: hidden root verbs; the repo host is read through repo-host@1.

func candidatesCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"repos", "candidates"},
		Summary: "list the repositories the box's repo host credential can see (the repos add wizard asks it)",
		Where:   cli.OnBox,
		Needs:   cli.NeedRoot | cli.NeedInstalled,
		Remote:  cli.RemotePassthrough,
		Hidden:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("repos candidates takes no arguments")
		}
		return repoflow.CandidatesOf(ctx, &e.Env)
	})
}

func inspectCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"repos", "inspect"},
		Args:    "OWNER/REPO",
		Summary: "show a repository's default branch, visibility and proposed setup and test commands (the repos add wizard asks it)",
		Where:   cli.OnBox,
		Needs:   cli.NeedRoot | cli.NeedInstalled,
		Remote:  cli.RemotePassthrough,
		Hidden:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 1 || !box.ValidRepoSlug(args[0]) {
			return nil, flow.Usagef("repos inspect needs one repository, OWNER/REPO")
		}
		return repoflow.InspectOf(ctx, &e.Env, args[0])
	})
}
