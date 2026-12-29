package repos

import (
	"context"
	"encoding/json"
	"flag"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// repos set and remove: repoflow's plain checks and summary first, then the box's repos.* operation planned, the plan
// shown, `Apply the plan?` asked (unless --yes) and applied (opverb), as the web's dialog does.

func yesFlag(fs *flag.FlagSet, yes *bool) {
	fs.BoolVar(yes, "yes", false, "apply without asking")
}

// addPlanned: `repos add OWNER/REPO` without values, through repos.add as set and remove: the repo host asked and the
// entry checked first, then the commands not given detected (as the scripted form does), the plan shown,
// asked (unless --yes) and applied.
func addPlanned(ctx context.Context, e *cli.Env, slug string, r *addRequest) (cli.Result, error) {
	if err := e.Require(cli.NeedRoot, "repos add"); err != nil {
		return nil, err
	}
	q, done := e.Quiet()
	added, err := repoflow.PreviewAddRepo(ctx, &q.Env, slug, r.request())
	if err == nil && added.Note() != "" {
		warn(q, added.Note())
	}
	if err = done(err); err != nil {
		return nil, err
	}
	c := opverb.Change{Verb: "repos add", Op: "repos.add", Yes: r.yes, Again: "repos add " + strings.Join(r.words(slug), " ") + " --yes"}
	if err := opverb.CanApply(e, c); err != nil {
		return nil, err
	}
	if added.Probed && (len(r.setup) == 0 || len(r.test) == 0) { // the repo host answered: its files are asked too
		var in *Inspected
		err := opverb.Waiting(e, "Reading "+slug+"'s files", func() (err error) {
			in, err = local{e}.inspect(ctx, slug)
			return err
		})
		if err != nil {
			return nil, err
		}
		if len(r.setup) == 0 {
			r.setup = in.Proposal.Setup
		}
		if len(r.test) == 0 {
			r.test = in.Proposal.Test
		}
	}
	c.Args = func(step, digest string) any {
		return ops.RepoAddArgs{Slug: slug, Base: r.base, Setup: r.setup, Test: r.test, Step: step, Digest: digest}
	}
	return opverb.ApplyResult(ctx, e, added, c)
}

// boxArgs: the request's words for the box's own `repos add`.
func (r *addRequest) boxArgs(slug string) []string {
	if r.yes {
		return append(r.args(slug), "--yes")
	}
	return r.args(slug)
}

// forward runs `repos add ARGS` on the box this machine names, as root: over ssh -t on this terminal, where the box
// asks; else (no terminal here, ABOX_NON_INTERACTIVE=1, or --json) without one, the box's hints relayed in this
// machine's form.
func forward(ctx context.Context, e *cli.Env, client *remote.Client, args []string) error {
	b, err := client.Box(e.BoxName)
	if err != nil {
		return err
	}
	if e.JSON {
		args = append(args, "--json")
	}
	req := remote.Request{From: e, Box: b, Verb: []string{"repos", "add"}, Args: args, Mode: remote.ModeInteractive, Root: true}
	s := e.Session
	if e.NoTerminalForBox(e.JSON) != "" {
		req.NoTerminal = true
		var done func()
		s, done = e.RelayHints(b.Name, !e.JSON)
		defer done()
	}
	_, err = client.Exec(ctx, s, req)
	e.JSON = false // the box wrote the answer, its JSON too
	return flow.WithExitCode(err)
}

// setArgs: repos.set's arguments for f (a limit of 0 removes the repository's own: null).
func setArgs(slug string, f box.RepoFields) opverb.StepArgs {
	fields := ops.RepoSetFields{Base: f.Base, Setup: f.Setup, Test: f.Test, Enabled: f.Enabled, TimeoutMin: f.TimeoutMin,
		Harness: f.Harness}
	if f.MaxParallelRuns != nil {
		fields.MaxParallelRuns = json.RawMessage("null")
		if *f.MaxParallelRuns > 0 {
			fields.MaxParallelRuns = json.RawMessage(strconv.Itoa(*f.MaxParallelRuns))
		}
	}
	toggle := func(t *box.Toggle) json.RawMessage {
		switch {
		case t == nil:
			return nil
		case *t == box.ToggleDefault:
			return json.RawMessage("null")
		}
		return json.RawMessage(strconv.FormatBool(*t == box.ToggleOn))
	}
	fields.NewThreadHint, fields.PlanFirst, fields.KeepPlan = toggle(f.NewThreadHint), toggle(f.PlanFirst), toggle(f.KeepPlan)
	if f.PlanFolder != nil {
		fields.PlanFolder = json.RawMessage("null")
		if *f.PlanFolder != "" {
			fields.PlanFolder, _ = json.Marshal(*f.PlanFolder)
		}
	}
	if f.HandoffTokens != nil {
		fields.HandoffTokens = json.RawMessage("null")
		if *f.HandoffTokens > 0 {
			fields.HandoffTokens = json.RawMessage(strconv.Itoa(*f.HandoffTokens))
		}
	}
	return func(step, digest string) any {
		return ops.RepoSetArgs{Slug: slug, Fields: fields, Step: step, Digest: digest}
	}
}

// setWords: repos set's words for f, each command quoted as a shell word.
func setWords(slug string, f box.RepoFields) []string {
	words := []string{slug}
	if f.Base != nil {
		words = append(words, "--base", render.ShellWord(*f.Base))
	}
	cmds := func(flag string, list *[]string) {
		if list == nil {
			return
		}
		if len(*list) == 0 {
			words = append(words, flag, "''")
		}
		for _, c := range *list {
			words = append(words, flag, render.ShellWord(c))
		}
	}
	cmds("--setup", f.Setup)
	cmds("--test", f.Test)
	if f.Enabled != nil {
		words = append(words, "--enabled", strconv.FormatBool(*f.Enabled))
	}
	if f.TimeoutMin != nil {
		words = append(words, "--timeout-min", strconv.Itoa(*f.TimeoutMin))
	}
	if f.MaxParallelRuns != nil {
		n := "none"
		if *f.MaxParallelRuns > 0 {
			n = strconv.Itoa(*f.MaxParallelRuns)
		}
		words = append(words, "--max-parallel-runs", n)
	}
	if f.Harness != nil {
		words = append(words, "--harness", render.ShellWord(*f.Harness))
	}
	for _, t := range []struct {
		flag string
		to   *box.Toggle
	}{{"--new-thread-hint", f.NewThreadHint}, {"--plan-first", f.PlanFirst}, {"--keep-plan", f.KeepPlan}} {
		if t.to != nil {
			words = append(words, t.flag, [...]string{"default", "true", "false"}[*t.to])
		}
	}
	if f.PlanFolder != nil {
		folder := "default"
		if *f.PlanFolder != "" {
			folder = render.ShellWord(*f.PlanFolder)
		}
		words = append(words, "--plan-folder", folder)
	}
	if f.HandoffTokens != nil {
		n := "default"
		if *f.HandoffTokens > 0 {
			n = strconv.Itoa(*f.HandoffTokens)
		}
		words = append(words, "--handoff-tokens", n)
	}
	return words
}
