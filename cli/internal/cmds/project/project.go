// Package project holds `abox project ...`: add, set and remove check the edit in plain words (repoflow), then plan
// and apply it through the box's projects.* operations, as the web's dialog does (opverb); on a client the verb runs
// on the box over ssh -t, sudo asked once. The laptop's copy of the configuration follows at its next sync.
package project

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// Register adds the verbs. add, set, rename and remove ask (Apply the plan?), so they are RemoteInteractive.
func Register(reg *cli.Registry) {
	reg.Add(listCommand(), showCommand(), addCommand(), setCommand(), renameCommand(), removeCommand())
}

// List: list's answer, one line per project (show gives the rest).
type List struct {
	*repoflow.ProjectList
}

func (l *List) Human(w io.Writer, r *render.Renderer) {
	if len(l.Projects) == 0 {
		l.ProjectList.Human(w, r)
		return
	}
	for _, p := range l.Projects {
		fmt.Fprintf(w, "%s: %s\n", p.Name, strings.Join(p.Repos, ", "))
	}
}

func listCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"project", "list"},
		Summary: "list the projects and their repositories",
		Where:   cli.OnBox,
		Remote:  cli.RemotePassthrough,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) > 0 {
			return nil, flow.Usagef("project list takes no arguments")
		}
		l, err := repoflow.ReadProjects(ctx, &e.Env)
		if err != nil {
			return nil, err
		}
		return &List{l}, nil
	})
}

func showCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:     []string{"project", "show"},
		Args:     "NAME",
		Summary:  "show a project's repositories, limits and whether it is applied",
		Examples: []string{"abox project show shop"},
		Where:    cli.OnBox,
		Remote:   cli.RemotePassthrough,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 1 || args[0] == "" {
			return nil, flow.Usagef("project show needs one project, NAME")
		}
		pp, a, err := repoflow.Start(ctx, &e.Env, "no admin configuration at FILE. Run the installer first")
		if err != nil {
			return nil, err
		}
		doc, err := repoflow.ReadAdmin(&e.Env, a.File)
		if err != nil {
			return nil, err
		}
		entry, err := repoflow.ProjectsOf(doc).Named(args[0])
		if err != nil {
			return nil, err
		}
		return shownOf(entry, box.ConfigFrom(doc), apply.ReadConfig(e.FS, pp.ConfigDeployed)), nil
	})
}

// whole parses a flag's whole number from 0.
func whole(name, unit string, to **int) func(string) error {
	return func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return fmt.Errorf("--%s takes a whole number%s", name, unit)
		}
		*to = &n
		return nil
	}
}

type addRequest struct {
	maxParallelRuns, timeoutMin *int
	yes                         bool
}

func yesFlag(fs *flag.FlagSet, yes *bool) {
	fs.BoolVar(yes, "yes", false, "apply without asking")
}

// again: the verb's words with --yes, for the hint when it cannot ask.
func again(verb string, words ...string) string {
	return strings.Join(append(append([]string{verb}, words...), "--yes"), " ")
}

func addCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:      []string{"project", "add"},
		Args:      "NAME OWNER/REPO...",
		Summary:   "add a project of one or more repositories",
		Examples:  []string{"abox project add shop acme/api acme/web --max-parallel-runs 2"},
		Where:     cli.OnBox,
		Remote:    cli.RemoteInteractive,
		SudoOnBox: true,
	}, func(fs *flag.FlagSet, r *addRequest) {
		yesFlag(fs, &r.yes)
		fs.Func("max-parallel-runs", "`N` runs at once, 1 to 4", whole("max-parallel-runs", "", &r.maxParallelRuns))
		fs.Func("timeout-min", "a run's limit in `MINUTES`", whole("timeout-min", " of minutes", &r.timeoutMin))
	}, func(ctx context.Context, e *cli.Env, r *addRequest, args []string) (cli.Result, error) {
		if len(args) < 2 {
			return nil, flow.Usagef("project add needs a name and its repositories, NAME OWNER/REPO...")
		}
		p := repoflow.NewProject{Name: args[0], Repos: args[1:]}
		if r.maxParallelRuns != nil {
			p.MaxParallelRuns = *r.maxParallelRuns
		}
		if r.timeoutMin != nil {
			p.TimeoutMin = *r.timeoutMin
		}
		added, err := repoflow.PreviewAddProject(ctx, &e.Env, p)
		if err != nil {
			return nil, err
		}
		stepArgs := func(step, digest string) any {
			return ops.ProjectAddArgs{Name: p.Name, Repos: p.Repos, MaxParallelRuns: p.MaxParallelRuns, TimeoutMin: p.TimeoutMin,
				Step: step, Digest: digest}
		}
		return opverb.ApplyResult(ctx, e, added, opverb.Change{Verb: "project add", Op: "projects.add", Args: stepArgs, Yes: r.yes,
			Again: again("project add", addWords(p)...)})
	})
}

func setCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"project", "set"},
		Args:    "NAME",
		Summary: "change a project's repositories or limits",
		Long:    "A limit of 0 removes it.",
		Examples: []string{
			"abox project set shop --add acme/docs --remove acme/web",
		},
		Where:     cli.OnBox,
		Remote:    cli.RemoteInteractive,
		SudoOnBox: true,
	}, func(fs *flag.FlagSet, r *setRequest) {
		f := &r.f
		yesFlag(fs, &r.yes)
		fs.Func("add", "add `OWNER/REPO`, moving it from another project (repeatable)", func(v string) error {
			if v == "" {
				return errors.New("--add takes a repository, OWNER/REPO")
			}
			f.Add = append(f.Add, v)
			return nil
		})
		fs.Func("remove", "remove `OWNER/REPO` (repeatable)", func(v string) error {
			if v == "" {
				return errors.New("--remove takes a repository, OWNER/REPO")
			}
			f.Remove = append(f.Remove, v)
			return nil
		})
		fs.Func("max-parallel-runs", "`N` runs at once, 1 to 4", whole("max-parallel-runs", "", &f.MaxParallelRuns))
		fs.Func("timeout-min", "a run's limit in `MINUTES`", whole("timeout-min", " of minutes", &f.TimeoutMin))
		fs.Func("harness", "its harness `ID` ('' clears it)", func(v string) error {
			id, err := repoflow.HarnessFlag(v)
			f.Harness = &id
			return err
		})
	}, func(ctx context.Context, e *cli.Env, r *setRequest, args []string) (cli.Result, error) {
		if len(args) != 1 || args[0] == "" {
			return nil, flow.Usagef("project set needs one project, NAME")
		}
		return setProject(ctx, e, args[0], r) // no change applies the project as configured
	})
}

func removeCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:      []string{"project", "remove"},
		Args:      "NAME",
		Summary:   "remove a project (its repositories stay)",
		Examples:  []string{"abox project remove shop"},
		Where:     cli.OnBox,
		Remote:    cli.RemoteInteractive,
		SudoOnBox: true,
	}, func(fs *flag.FlagSet, yes *bool) {
		yesFlag(fs, yes)
	}, func(ctx context.Context, e *cli.Env, yes *bool, args []string) (cli.Result, error) {
		if len(args) != 1 || args[0] == "" {
			return nil, flow.Usagef("project remove needs one project, NAME")
		}
		removed, err := repoflow.PreviewRemoveProject(ctx, &e.Env, args[0])
		if err != nil {
			return nil, err
		}
		args0 := args[0]
		stepArgs := func(step, digest string) any { return ops.ProjectRemoveArgs{Name: args0, Step: step, Digest: digest} }
		return opverb.ApplyResult(ctx, e, removed, opverb.Change{Verb: "project remove", Op: "projects.remove", Args: stepArgs, Yes: *yes,
			Again: again("project remove", args0)})
	})
}

func renameCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:      []string{"project", "rename"},
		Args:      "NAME NEW",
		Summary:   "rename a project",
		Examples:  []string{"abox project rename shop store"},
		Where:     cli.OnBox,
		Remote:    cli.RemoteInteractive,
		SudoOnBox: true,
	}, func(fs *flag.FlagSet, yes *bool) {
		yesFlag(fs, yes)
	}, func(ctx context.Context, e *cli.Env, yes *bool, args []string) (cli.Result, error) {
		if len(args) != 2 || args[0] == "" || args[1] == "" {
			return nil, flow.Usagef("project rename needs a project and its new name, NAME NEW")
		}
		name, next := args[0], args[1]
		renamed, err := repoflow.PreviewRenameProject(ctx, &e.Env, name, next)
		if err != nil {
			return nil, err
		}
		stepArgs := func(step, digest string) any {
			return ops.ProjectRenameArgs{Name: name, New: next, Step: step, Digest: digest}
		}
		return opverb.ApplyResult(ctx, e, renamed, opverb.Change{Verb: "project rename", Op: "projects.rename", Args: stepArgs, Yes: *yes,
			Again: again("project rename", name, next)})
	})
}
