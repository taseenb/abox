package repos

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// scripted is `repos add OWNER/REPO` with values (--env-file), quiet, as the planned form runs: the repo host asked and
// the commands not given detected first, then repos.add planned, its plan shown and Apply the plan? asked (unless
// --yes), then the values set and the plan applied with its digest, one step each. Nothing is applied without its plan
// (no terminal: nothing changes, the --yes command named).
func scripted(ctx context.Context, e *cli.Env, s side, slug string, r *addRequest) (cli.Result, error) {
	specs, values, err := scriptedValues(e, r)
	defer destroy(values)
	if err != nil {
		return nil, err
	}
	if err := s.preview(ctx, slug, r); err != nil {
		return nil, err
	}
	hint := render.BoxHint
	if e.BoxName != "" { // run on the client: its own command, which no relay rewrites
		hint = e.BoxHint(e.BoxName)
	}
	c := opverb.Change{Verb: "repos add", Op: "repos.add", Yes: r.yes, Again: "repos add " + strings.Join(r.words(slug), " ") + " --yes", Hint: hint}
	if err := opverb.CanApply(e, c); err != nil {
		return nil, err
	}
	if len(r.setup) == 0 || len(r.test) == 0 {
		var in *Inspected
		err := opverb.Waiting(e, "Reading "+slug+"'s files", func() (err error) {
			in, err = s.inspect(ctx, slug)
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
	args := func(step, digest string) any {
		return ops.RepoAddArgs{Slug: slug, Base: r.base, Setup: r.setup, Test: r.test, Step: step, Digest: digest}
	}
	var p *ops.Planned
	err = opverb.Waiting(e, "Planning the change", func() (err error) {
		p, err = opverb.PlanOf(ctx, e, s.do, c.Op, args)
		return err
	})
	if err != nil {
		return nil, err
	}
	if ok, err := opverb.ShowAndAsk(ctx, e, p, r.yes, opverb.ApplyQuestion); !ok {
		return nil, err
	}
	if len(specs) > 0 {
		e.Step("Setting "+render.Count(len(specs), "value"), func() (bool, string) {
			if err = s.put(ctx, slug, specs, values); err != nil {
				return false, "Its values were not set"
			}
			return true, "Set " + render.Count(len(specs), "value")
		})
		if err != nil {
			return nil, err
		}
	}
	if applied, err := opverb.Applying(ctx, e, opverb.ApplyingConfig, s.do, c.Op, args(ops.StepApply, p.Digest)); err != nil {
		if applied != nil {
			fmt.Fprintf(e.Err, "abox: the change is kept in the admin's file but not applied. Run %sdoctor to see why\n", hint)
		}
		return nil, err
	}
	return &RepoAdded{Slug: slug, Values: len(specs), Applied: true}, nil
}

// words: the request's words for its --yes command, each a shell word.
func (r *addRequest) words(slug string) []string {
	words := []string{slug}
	if r.base != "" {
		words = append(words, "--base", render.ShellWord(r.base))
	}
	for _, c := range r.setup {
		words = append(words, "--setup", render.ShellWord(c))
	}
	for _, c := range r.test {
		words = append(words, "--test", render.ShellWord(c))
	}
	if r.envFile != "" {
		words = append(words, "--env-file", render.ShellWord(r.envFile))
	}
	for _, v := range r.secrets {
		words = append(words, "--secret", render.ShellWord(v))
	}
	for _, v := range r.plain {
		words = append(words, "--plain", render.ShellWord(v))
	}
	return words
}

// scriptedValues: the --env-file variables --secret and --plain name (others listed); all checked first.
func scriptedValues(e *cli.Env, r *addRequest) ([]repoflow.Spec, []secret.Secret, error) {
	if r.envFile == "" {
		if len(r.secrets)+len(r.plain) > 0 {
			return nil, nil, flow.Usagef("--secret and --plain name variables of --env-file FILE")
		}
		return nil, nil, nil
	}
	want := map[string]repoflow.Spec{}
	for _, s := range r.secrets {
		name, hosts, ok := strings.Cut(s, "@")
		if !ok || name == "" || hosts == "" {
			return nil, nil, flow.Usagef("--secret takes NAME@HOST[,HOST], not %q", s)
		}
		want[name] = repoflow.Spec{Name: name, Class: box.ClassSecret, Hosts: strings.Split(hosts, ",")}
	}
	for _, name := range r.plain {
		if _, twice := want[name]; twice {
			return nil, nil, flow.Usagef("%s is named twice", name)
		}
		want[name] = repoflow.Spec{Name: name, Class: box.ClassPlain}
	}
	entries, err := sys.ReadDotenv(e.FS, r.envFile)
	if err != nil {
		return nil, nil, err
	}
	var specs []repoflow.Spec
	var values []secret.Secret
	var skipped, bad []string
	found := map[string]bool{}
	for _, x := range entries {
		sp, ok := want[x.Name]
		if !ok {
			if x.Name != "" {
				skipped = append(skipped, x.Name)
			}
			x.Value.Destroy()
			continue
		}
		found[x.Name] = true
		if x.Problem != "" {
			bad = append(bad, x.Name+": "+x.Problem)
		}
		bad = append(bad, repoflow.CheckSpec(sp, x.Value, nil)...)
		specs = append(specs, sp)
		values = append(values, x.Value)
	}
	for name := range want {
		if !found[name] {
			bad = append(bad, fmt.Sprintf("%s: %s has no such variable", name, r.envFile))
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		fmt.Fprintln(e.Err, "abox: "+strings.Join(bad, "\nabox: "))
		return nil, values, errors.New("nothing was changed")
	}
	if len(skipped) > 0 {
		warn(e, "these variables are skipped, because --secret and --plain do not name them: "+strings.Join(skipped, ", "))
	}
	return specs, values, nil
}
