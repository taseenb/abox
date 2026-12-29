package project

import (
	"context"
	"fmt"
	"strconv"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// The verbs that change projects: repoflow's plain checks and summary first, then the box's operation planned, the
// plan shown, `Apply the plan?` asked (unless --yes) and applied (opverb). A no changes nothing.

type setRequest struct {
	f   box.ProjectFields
	yes bool
}

// setProject: a repository added from another project is a move, asked for each (`--yes` moves); a no changes nothing.
func setProject(ctx context.Context, e *cli.Env, name string, r *setRequest) (cli.Result, error) {
	f := r.f
	f.Move = true // the preview says which additions are moves
	set, err := repoflow.PreviewSetProject(ctx, &e.Env, name, f)
	if err != nil {
		return nil, err
	}
	c := opverb.Change{Verb: "project set", Op: "projects.set", Yes: r.yes, Again: again("project set", setWords(name, r.f)...)}
	if err := opverb.CanApply(e, c); err != nil {
		return nil, err
	}
	if !r.yes {
		for _, m := range set.Moves {
			q := opverb.Asked{Question: fmt.Sprintf("%s is in the project %s. Move it to %s? [y/N] ", m.Repo, m.From, m.To),
				Declined: "nothing was changed"}
			if ok, err := opverb.Ask(e, q); !ok {
				return nil, err
			}
		}
	}
	move := len(set.Moves) > 0
	c.Args = func(step, digest string) any {
		return ops.ProjectSetArgs{Name: name, Add: r.f.Add, Remove: r.f.Remove, MaxParallelRuns: r.f.MaxParallelRuns,
			TimeoutMin: r.f.TimeoutMin, Harness: r.f.Harness, Move: move, Step: step, Digest: digest}
	}
	return opverb.ApplyResult(ctx, e, set, c)
}

// addWords: project add's words for p.
func addWords(p repoflow.NewProject) []string {
	words := append([]string{p.Name}, p.Repos...)
	if p.MaxParallelRuns != 0 {
		words = append(words, "--max-parallel-runs", strconv.Itoa(p.MaxParallelRuns))
	}
	if p.TimeoutMin != 0 {
		words = append(words, "--timeout-min", strconv.Itoa(p.TimeoutMin))
	}
	return words
}

// setWords: project set's words for f.
func setWords(name string, f box.ProjectFields) []string {
	words := []string{name}
	for _, r := range f.Add {
		words = append(words, "--add", r)
	}
	for _, r := range f.Remove {
		words = append(words, "--remove", r)
	}
	if f.MaxParallelRuns != nil {
		words = append(words, "--max-parallel-runs", strconv.Itoa(*f.MaxParallelRuns))
	}
	if f.TimeoutMin != nil {
		words = append(words, "--timeout-min", strconv.Itoa(*f.TimeoutMin))
	}
	if f.Harness != nil && *f.Harness == "" {
		words = append(words, "--harness", "''")
	} else if f.Harness != nil {
		words = append(words, "--harness", *f.Harness)
	}
	return words
}
