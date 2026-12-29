package askcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/skills"
	"github.com/taseenb/abox/cli/internal/sys"
)

// An answer's proposals: after the answer, abox ask lists them. Without a terminal they are commands to run by hand; on
// one the admin chooses, and each chosen is planned by its operation, its plan shown, then applied only after a yes (no
// by default). The proposal is the model's: every string of it is cleaned before it is shown, and nothing applies one
// but its operation's plan and that yes. On the box the operations run here (opverb.DoAsk); from a client on the box,
// through `abox admin op --ask NAME`. Either way the audit says via "ask".

// Pull brings a client's copy of the box's config.json up to date after a change made there (the client's PullAfter).
type Pull func(ctx context.Context, e *cli.Env, client *remote.Client, b remote.Box)

// opRunner runs operation name with args (JSON), its result's JSON back.
type opRunner func(ctx context.Context, e *cli.Env, name string, args json.RawMessage) (json.RawMessage, error)

// proposer: how abox ask reaches the box's operations for a proposal, and what it says the commands are.
type proposer struct {
	run   opRunner
	hint  string // the start of a command on this machine: "sudo abox ", "abox -b lab "
	after func() // after a configuration change applied (a client's pull); nil: nothing
}

// onBoxProposer: the box's operations here.
func onBoxProposer() proposer {
	return proposer{run: opverb.DoAsk, hint: render.BoxHint}
}

// clientProposer: the box's operations through `abox admin op --ask`, the client's config pulled after a change.
func clientProposer(ctx context.Context, e *cli.Env, client *remote.Client, pull Pull) proposer {
	p := proposer{hint: e.BoxHint(e.BoxName), run: func(ctx context.Context, q *cli.Env, name string, args json.RawMessage) (json.RawMessage, error) {
		return opFromClient(ctx, q, client, name, args)
	}}
	if pull != nil {
		p.after = func() {
			if b, err := client.Box(e.BoxName); err == nil {
				pull(ctx, e, client, b)
			}
		}
	}
	return p
}

// command: p's command as this machine runs it.
func (pr proposer) command(p ops.Proposal) string {
	return pr.hint + render.Line(strings.TrimPrefix(p.Command, "abox "))
}

// offer follows the answer with its proposals: listed as commands without a terminal; on one, the admin's choice.
func offer(ctx context.Context, e *cli.Env, pr proposer, proposals []ops.Proposal) error {
	if !cli.CanAsk(e) {
		fmt.Fprintln(e.Out, "\nThe answer proposes these commands. Run one yourself to apply it:")
		for _, p := range proposals {
			if p.Kind == "skill" {
				name := skillName(p)
				fmt.Fprintf(e.Out, "  save the block as %s/%s, then run %sskills add %s\n", name, skills.Entry, pr.hint, name)
				continue
			}
			fmt.Fprintf(e.Out, "  %s\n", pr.command(p))
		}
		return nil
	}
	changes := "changes"
	if len(proposals) == 1 {
		changes = "change"
	}
	fmt.Fprintf(e.Out, "\nThe answer proposes %d %s. Each is applied only after you read its plan and say yes.\n", len(proposals), changes)
	for i, p := range proposals {
		fmt.Fprintf(e.Out, "%d. %s\n  %s\n", i+1, render.Line(p.Summary), pr.command(p))
	}
	typed, err := e.Prompt.Ask("Apply which? Enter their numbers, or nothing for none: ")
	switch {
	case errors.Is(err, sys.ErrInterrupted):
		fmt.Fprintln(e.Err, "nothing was changed")
		return flow.Exit(130)
	case err != nil:
		return err
	}
	chosen, ok := choices(typed, len(proposals))
	switch {
	case !ok:
		fmt.Fprintf(e.Out, "Enter numbers from 1 to %d, so nothing was changed\n", len(proposals))
		return nil
	case len(chosen) == 0:
		fmt.Fprintln(e.Out, "nothing was changed")
		return nil
	}
	for _, n := range chosen {
		p := proposals[n-1]
		fmt.Fprintf(e.Out, "\n%d. %s\n", n, pr.command(p))
		if err := pr.apply(ctx, e, p); err != nil {
			return err
		}
	}
	return nil
}

// choices: the numbers typed (spaces or commas between them), each from 1 to n, in order, each once.
func choices(typed string, n int) ([]int, bool) {
	var out []int
	for _, word := range strings.FieldsFunc(typed, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' }) {
		k, err := strconv.Atoi(word)
		if err != nil || k < 1 || k > n {
			return nil, false
		}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out, true
}

// nothingToChange: a plan whose change the box already has: said, and nothing asked.
const nothingToChange = "Nothing to change: the box already has this."

// apply plans p under a spinner, shows the plan, asks, and applies it as one step. A refusal or failure says why (the
// command's error) and ends the offer.
func (pr proposer) apply(ctx context.Context, e *cli.Env, p ops.Proposal) error {
	plan, err := withStep(p.Args, ops.StepPlan, "")
	if err != nil {
		return err
	}
	q, done := e.Quiet()
	var raw json.RawMessage
	err = opverb.Waiting(q, "Planning the change", func() (err error) {
		raw, err = pr.run(ctx, q.Logged(), p.Op, plan)
		return err
	})
	if err = done(err); err != nil {
		return err
	}
	var digest string
	if p.Op == "skills.write" {
		var planned ops.SkillsPlanned
		if err := json.Unmarshal(raw, &planned); err != nil || planned.Digest == "" {
			return errors.New("the box's plan is not what this abox expects. Run abox update to bring both to the same release")
		}
		drawSkills(e.Out, planned)
		if planned.Unchanged {
			fmt.Fprintln(e.Out, nothingToChange)
			return nil
		}
		digest = planned.Digest
	} else {
		var planned ops.Planned
		if err := json.Unmarshal(raw, &planned); err != nil || planned.Plan == nil {
			return errors.New("the box's plan is not what this abox expects. Run abox update to bring both to the same release")
		}
		if c := planned.Consent; c != nil {
			extflow.DrawConsent(e.Out, c)
			if c.RootEquivalent() || !c.OK {
				return fmt.Errorf("abox ask does not add this extension. Run %sext add %s yourself to read its consent and add it",
					pr.hint, render.Line(c.ID))
			}
		}
		if planned.Unchanged {
			fmt.Fprintln(e.Out, nothingToChange)
			return nil
		}
		extflow.DrawPlan(e.Out, planned.Plan)
		for _, w := range planned.Warnings {
			e.Warnf("%s", w)
		}
		if planned.Digest == "" {
			return errors.New("the change makes a configuration that is not valid, so nothing was changed")
		}
		digest = planned.Digest
	}
	if ok, err := opverb.Ask(e, opverb.Asked{Question: "Apply this change? [y/N] ", Declined: "nothing was changed"}); !ok {
		return err
	}
	args, err := withStep(p.Args, ops.StepApply, digest)
	if err != nil {
		return err
	}
	return pr.applying(ctx, e, p, args)
}

// applying: the apply as one step, "✓ Applied · agentd reloaded" or "✓ Saved the skill NAME".
func (pr proposer) applying(ctx context.Context, e *cli.Env, p ops.Proposal, args json.RawMessage) error {
	q, done := e.Quiet()
	var err error
	if p.Op == "skills.write" {
		name := skillName(p)
		q.Step("Saving the skill "+name, func() (bool, string) {
			if _, err = pr.run(ctx, q.Logged(), p.Op, args); err != nil {
				return false, "The skill " + name + " was not saved"
			}
			return true, "Saved the skill " + name
		})
		return done(err)
	}
	w := opverb.ApplyingConfig
	q.Step(w.Running, func() (bool, string) {
		var raw json.RawMessage
		raw, err = pr.run(ctx, q.Logged(), p.Op, args)
		var applied ops.ConfigApplied
		_ = json.Unmarshal(raw, &applied)
		if err != nil {
			if len(applied.ExtensionsFailed) > 0 {
				return false, apply.NotAppliedWords(err, applied.ExtensionsFailed)
			}
			return false, w.Failed
		}
		return true, w.Done + " · " + apply.UnitWords(applied.Restarted, applied.Reloaded)
	})
	if err = done(err); err != nil {
		return err
	}
	if pr.after != nil {
		pr.after()
	}
	return nil
}

// drawSkills: what each skill becomes: a new one's files in full, a replaced one's diff, a removed one's name.
func drawSkills(w io.Writer, planned ops.SkillsPlanned) {
	for _, s := range planned.Skills {
		name := render.Line(s.Name)
		switch {
		case s.Action == "remove":
			fmt.Fprintf(w, "The skill %s is removed.\n", name)
		case s.Action == "replace" && len(s.Diff) > 0:
			fmt.Fprintf(w, "The skill %s replaces the one the box holds. The change:\n", name)
			for _, line := range s.Diff {
				fmt.Fprintf(w, "  %s\n", render.Line(line))
			}
		case s.Action == "replace":
			fmt.Fprintf(w, "The skill %s is the one the box holds: nothing in it changes.\n", name)
		default:
			fmt.Fprintf(w, "The skill %s is new. Its files:\n", name)
			for _, f := range s.Files {
				if f.Binary {
					fmt.Fprintf(w, "%s (not text, %d bytes)\n", render.Line(f.Path), f.Bytes)
					continue
				}
				fmt.Fprintln(w, render.Line(f.Path))
				for _, line := range strings.Split(strings.TrimSuffix(f.Text, "\n"), "\n") {
					if line == "" {
						fmt.Fprintln(w)
						continue
					}
					fmt.Fprintf(w, "  %s\n", render.Line(line))
				}
			}
		}
	}
}

// skillName: the name of the skill a skills.write proposal saves.
func skillName(p ops.Proposal) string {
	var a ops.SkillsWriteArgs
	if json.Unmarshal(p.Args, &a) != nil || len(a.Put) == 0 {
		return "skill"
	}
	return render.Line(a.Put[0].Name)
}

// withStep: args with step and, for an apply, the plan's digest.
func withStep(args json.RawMessage, step, digest string) (json.RawMessage, error) {
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(args, &fields); err != nil {
		return nil, fmt.Errorf("the proposal's arguments: %w", err)
	}
	fields["step"], _ = json.Marshal(step)
	if digest != "" {
		fields["digest"], _ = json.Marshal(digest)
	}
	return json.Marshal(fields)
}

// opFromClient runs the box's operation name for the ask (`abox admin op --ask NAME`): the result's JSON back, or the
// operation's own words.
func opFromClient(ctx context.Context, e *cli.Env, client *remote.Client, name string, args json.RawMessage) (json.RawMessage, error) {
	b, err := client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	res, err := opverb.BoxOp(ctx, e, client, b, []string{"--ask", name}, args)
	var refused *ops.Error
	switch {
	case errors.As(err, &refused):
		return nil, errors.New(refused.Detail)
	case err == nil && len(res) == 0:
		return nil, opverb.ErrBoxAnswer
	}
	return res, err
}
