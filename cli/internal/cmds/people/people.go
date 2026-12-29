// Package people holds `abox people ...`: add and remove check the edit in plain words (repoflow), then plan and apply
// it through the box's people.* operations, as `abox project` does (opverb); on a client the verb runs on the box over
// ssh -t, sudo asked once. The laptop's copy of the configuration follows at its next sync.
package people

import (
	"context"
	"flag"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// Register adds the verbs. add and remove ask (Apply the plan?), so they are RemoteInteractive.
func Register(reg *cli.Registry) {
	reg.Add(listCommand(), addCommand(), removeCommand())
}

func listCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:      []string{"people", "list"},
		Summary:   "list the people lists and recent refusals",
		Where:     cli.OnBox,
		Remote:    cli.RemoteDecode,
		Decode:    cli.DecodeAs[*repoflow.PeopleLists],
		SudoOnBox: true, // the refusals are the service account's: sudo asked once, as abox history
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) > 0 {
			return nil, flow.Usagef("people list takes no arguments")
		}
		return repoflow.ReadPeople(ctx, &e.Env, func(p box.Paths) *box.Config { return apply.ReadConfig(e.FS, p.ConfigDeployed) })
	})
}

type request struct {
	project string
	yes     bool
}

func flags(fs *flag.FlagSet, r *request) {
	fs.BoolVar(&r.yes, "yes", false, "apply without asking")
	fs.StringVar(&r.project, "project", "", "change project `NAME`'s own list")
}

// again: the verb's words with --yes, for the hint when it cannot ask.
func again(verb string, r *request, words ...string) string {
	if r.project != "" {
		words = append(words, "--project", r.project)
	}
	return strings.Join(append(append([]string{verb}, words...), "--yes"), " ")
}

func addCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"people", "add"},
		Args:    "NAME ID...",
		Summary: "add a person or ids to a list",
		Long:    "An id is SOURCE:HANDLE. A listed name gets the new ids.",
		Examples: []string{
			"sudo abox people add alice github:alice",
			"sudo abox people add alice slack:U024BE7LH",
		},
		Where:     cli.OnBox,
		Remote:    cli.RemoteInteractive,
		SudoOnBox: true,
	}, flags, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		if len(args) < 2 || args[0] == "" {
			return nil, flow.Usagef("people add needs a name and one or more ids, NAME ID...")
		}
		name, ids := args[0], args[1:]
		added, err := repoflow.PreviewAddPerson(ctx, &e.Env, name, ids, r.project)
		if err != nil {
			return nil, err
		}
		stepArgs := func(step, digest string) any {
			return ops.PersonAddArgs{Name: name, IDs: ids, Project: r.project, Step: step, Digest: digest}
		}
		return opverb.ApplyResult(ctx, e, added, opverb.Change{Verb: "people add", Op: "people.add", Args: stepArgs, Yes: r.yes,
			Again: again("people add", r, args...)})
	})
}

func removeCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:      []string{"people", "remove"},
		Args:      "NAME|ID",
		Summary:   "remove a person or id from a list",
		Long:      "An id removes only that id, and its person when none is left.",
		Examples:  []string{"sudo abox people remove github:bob --project shop"},
		Where:     cli.OnBox,
		Remote:    cli.RemoteInteractive,
		SudoOnBox: true,
	}, flags, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		if len(args) != 1 || args[0] == "" {
			return nil, flow.Usagef("people remove needs one name or id, NAME|ID")
		}
		which := args[0]
		removed, err := repoflow.PreviewRemovePerson(ctx, &e.Env, which, r.project)
		if err != nil {
			return nil, err
		}
		stepArgs := func(step, digest string) any {
			a := ops.PersonRemoveArgs{Project: r.project, Step: step, Digest: digest}
			if strings.Contains(which, ":") {
				a.ID = which
			} else {
				a.Name = which
			}
			return a
		}
		return opverb.ApplyResult(ctx, e, removed, opverb.Change{Verb: "people remove", Op: "people.remove", Args: stepArgs, Yes: r.yes,
			Again: again("people remove", r, which)})
	})
}
