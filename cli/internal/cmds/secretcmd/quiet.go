package secretcmd

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/secret"
)

// The verbs that change the box's values run quiet (cli.Env.Quiet): the change is one step, the store's log (each value
// set or removed, the proxy's restart) its details; -v shows them, a failure prints them. A refusal and a warning stay
// on standard error.

// seal sets slug's values on this box: one step; then what a batch skipped, a plain value left unmasked, and what a
// secret lets the agents do.
func seal(ctx context.Context, e *cli.Env, slug string, specs []spec, values []secret.Secret, adding bool) error {
	q, done := e.Quiet()
	var res *repoflow.PutResult
	var err error
	q.Step(setting(slug, specs), func() (bool, string) {
		var s *repoflow.Values
		if s, err = repoflow.OpenValues(ctx, &q.Logged().Env); err == nil {
			s.Adding = adding
			res, err = s.Put(ctx, slug, specs, values)
		}
		if err != nil {
			return false, notSet(slug, specs)
		}
		return true, putLine(res)
	})
	if err != nil {
		return done(err)
	}
	for _, s := range res.Skipped {
		q.Progress.Warn("skipped " + s.Name + ": " + s.Why)
	}
	for _, v := range res.Put {
		if !v.Masked {
			q.Progress.Warn(v.Name + " is a short plain value, so abox does not mask it in what it publishes")
		}
	}
	if slices.ContainsFunc(res.Put, func(v repoflow.PutValue) bool { return v.Class == box.ClassSecret }) {
		fmt.Fprintln(q.Out, "during a run, the agents can use a secret on its hosts. Use test or sandbox keys, never production ones")
	}
	return done(nil)
}

// setting: the step's words while it runs.
func setting(slug string, specs []spec) string {
	if len(specs) == 1 {
		return "Setting " + specs[0].Name + " for " + slug
	}
	return fmt.Sprintf("Setting %d values for %s", len(specs), slug)
}

func notSet(slug string, specs []spec) string {
	if len(specs) == 1 {
		return "Setting " + specs[0].Name + " for " + slug + " failed"
	}
	return fmt.Sprintf("Setting %d values for %s failed", len(specs), slug)
}

// putLine: what was set, in a line: a secret's hosts, a plain value's reach.
func putLine(res *repoflow.PutResult) string {
	if len(res.Put) != 1 {
		names := make([]string, len(res.Put))
		for i, v := range res.Put {
			names[i] = v.Name
		}
		return fmt.Sprintf("Set %d values for %s: %s", len(res.Put), res.Repo, strings.Join(names, ", "))
	}
	v := res.Put[0]
	verb := "Set"
	if v.Replaced {
		verb = "Replaced"
	}
	if v.Class == box.ClassSecret {
		return fmt.Sprintf("%s secret %s for %s · sent to %s only", verb, v.Name, res.Repo, strings.Join(v.Hosts, ", "))
	}
	return fmt.Sprintf("%s %s for %s · a plain value the agents can read", verb, v.Name, res.Repo)
}

// drop removes slug's values named (none: every one) from this box: one step.
func drop(ctx context.Context, e *cli.Env, slug string, names []string) error {
	q, done := e.Quiet()
	what := "Removing " + slug + "'s values"
	if len(names) == 1 {
		what = "Removing " + names[0] + " from " + slug
	}
	var err error
	q.Step(what, func() (bool, string) {
		var s *repoflow.Values
		var res *repoflow.RemoveResult
		if s, err = repoflow.OpenValues(ctx, &q.Logged().Env); err == nil {
			res, err = s.Remove(ctx, slug, names)
		}
		if err != nil {
			return false, what + " failed"
		}
		return true, "Removed " + strings.Join(res.Removed, ", ") + " from " + res.Repo
	})
	return done(err)
}
