package extcmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
)

// `ext update`: an outside extension's new tree, from its git repository again (its ref, or --ref) or --from, staged
// (`ext stage --for ID`), shown as a diff with the plan (default no) and put in place by `ext update ID --staged HEX`.
// abox's own extensions update with abox.

type updateRequest struct {
	set       []string
	yes       bool
	allowRoot bool
	from      string
	path      string
	ref       string
	digest    string
	staged    string
	back      bool
	checkOnly bool
}

func (r *updateRequest) words(id string) []string {
	var out []string
	if id != "" { // none: the box asks which
		out = append(out, id)
	}
	for _, kv := range r.set {
		out = append(out, "--set", kv)
	}
	for _, f := range [][2]string{{"--ref", r.ref}, {"--digest", r.digest}, {"--staged", r.staged}} {
		if f[1] != "" {
			out = append(out, f[0], f[1])
		}
	}
	if r.back {
		out = append(out, "--back")
	}
	if r.checkOnly {
		out = append(out, "--check")
	}
	if r.yes {
		out = append(out, "--yes")
	}
	if r.allowRoot {
		out = append(out, allowRootFlag)
	}
	return out
}

func (r *updateRequest) check(args []string) error {
	switch {
	case r.checkOnly && (len(args) > 1 || r.yes || r.allowRoot || r.from != "" || r.path != "" || r.ref != "" || r.digest != "" ||
		r.staged != "" || r.back || len(r.set) > 0):
		return flow.Usagef("--check reads the newest tags and changes no tree, so it takes one extension's id at most and no other option")
	case r.checkOnly:
		return nil
	case len(args) != 1: // none on a terminal: chosen (check is then given a stand-in)
		return flow.Usagef("ext update takes one extension's id")
	case r.path != "" && r.from == "":
		return flow.Usagef("--path needs --from URL. Without --from, the update uses the recorded folder")
	case r.back && (r.ref != "" || r.from != "" || r.path != "" || r.staged != ""):
		return flow.Usagef("--back goes back to the tree kept from before the last update, so it does not take --ref, --from, --path or --staged")
	case r.from != "" && r.ref != "":
		return flow.Usagef("ext update takes --ref or --from, not both")
	case r.staged != "" && (r.from != "" || r.ref != ""):
		return flow.Usagef("--staged installs a tree that is already staged, so it does not take --from or --ref")
	case r.staged != "" && !r.yes:
		return flow.Usagef("ext update --staged needs --yes, because the consent was already given")
	case r.staged != "" && extflow.StagedHex(r.staged) != nil:
		return cliError(extflow.StagedHex(r.staged))
	case r.staged != "" && r.digest != "" && r.digest != "sha256:"+r.staged:
		return stagedDigest(r.digest, r.staged)
	case r.staged == "" && r.yes && r.digest == "":
		return needDigest
	}
	return nil
}

func updateCommand(client *remote.Client) *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "update"},
		Args:    "[ID]",
		Summary: "update an outside extension",
		Long:    "Fetches the newest tag or the recorded ref, shows the diff and plan, and asks.",
		Examples: []string{
			"abox ext update my-ext --ref v1.3.0",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(fs *flag.FlagSet, r *updateRequest) {
		fs.Func("set", "set an option, `KEY=VALUE` (repeatable)", func(s string) error {
			r.set = append(r.set, s)
			return nil
		})
		fs.BoolVar(&r.yes, "yes", false, "update without asking (needs --digest)")
		fs.BoolVar(&r.allowRoot, strings.TrimPrefix(allowRootFlag, "--"), false, allowRootUsage)
		fs.StringVar(&r.from, "from", "", "the new tree: a `SOURCE` folder, zip or https git URL[@REF]")
		fs.StringVar(&r.path, "path", "", "with a git URL: the extension's folder `DIR`")
		fs.StringVar(&r.ref, "ref", "", "the new git `REF` (a branch, tag or commit)")
		fs.StringVar(&r.digest, "digest", "", "the new tree's `DIGEST`")
		fs.BoolVar(&r.back, "back", false, "put the previous tree back")
		fs.BoolVar(&r.checkOnly, "check", false, "list newer tags")
		fs.StringVar(&r.staged, "staged", "", cli.HiddenFlag+"install the tree the box staged as `HEX` (what a client's --from calls)")
	}, func(ctx context.Context, e *cli.Env, r *updateRequest, args []string) (cli.Result, error) {
		asking := len(args) == 0 && r.staged == "" && !r.checkOnly && cli.CanAsk(e)
		if asking {
			args = []string{""}
		}
		if err := r.check(args); err != nil {
			return nil, err
		}
		id := ""
		if len(args) > 0 {
			id = args[0]
		}
		if e.BoxName != "" {
			if client == nil {
				return nil, errors.New("this build cannot reach boxes")
			}
			if r.from != "" {
				if id == "" { // the tree is this machine's: the box cannot ask which it updates
					return nil, flow.Usagef("ext update takes one extension's id")
				}
				return clientUpdateFrom(ctx, e, client, r, id)
			}
			return nil, forward(ctx, e, client, "update", r.words(id))
		}
		if err := e.Require(cli.NeedRoot, "ext update"); err != nil {
			return nil, err
		}
		if r.checkOnly {
			return checkTags(ctx, e, id)
		}
		if asking {
			chose, err := chosen(ctx, e, nil, nil, outsideInstalled)
			if err != nil {
				return nil, err
			}
			id = chose
		}
		q, done := e.Quiet()
		if r.staged != "" {
			changed, err := updateStaged(ctx, q, ops.ExtUpdateArgs{ID: id, Step: ops.StepApply, Digest: "sha256:" + r.staged,
				Unplanned: true, AllowRootEquivalent: r.allowRoot, Set: r.set}, "")
			if changed == nil {
				return nil, done(err)
			}
			return changed, done(err)
		}
		res, err := boxUpdate(ctx, q, r, id)
		return res, done(err)
	})
}

type UpdatedFrom struct {
	*extflow.Consent
	Updated *Changed `json:"updated,omitempty"`
}

func (*UpdatedFrom) Human(io.Writer, *render.Renderer) {}

func consentAndUpdate(e *cli.Env, r *updateRequest, c *extflow.Consent, update func(e *cli.Env) (*Changed, error)) (cli.Result, error) {
	if c.OK && c.Unchanged {
		if e.JSON {
			return &UpdatedFrom{Consent: withoutIconData(c)}, nil
		}
		fmt.Fprintf(e.Out, "nothing to update: %s %s is already at %s\n", render.Line(c.ID), render.Line(c.Version), render.Line(c.Digest))
		return &Changed{ID: c.ID, Action: "updated"}, nil
	}
	return consentAnd(e, r.yes, r.allowRoot, r.digest, c, updating, update, func(c *extflow.Consent, ch *Changed) cli.Result {
		return &UpdatedFrom{Consent: c, Updated: ch}
	})
}

func boxUpdate(ctx context.Context, e *cli.Env, r *updateRequest, id string) (cli.Result, error) {
	var res any
	what := "Fetching " + id + "'s new tree"
	if r.back {
		what = "Reading " + id + "'s previous tree"
	}
	err := opverb.Waiting(e, what, func() (err error) {
		res, err = do(ctx, e.Logged(), "ext.update", ops.ExtUpdateArgs{ID: id, Ref: r.ref, From: r.from, Path: r.path, Set: r.set, Step: ops.StepPlan, Back: r.back})
		return err
	})
	if err != nil {
		return nil, err
	}
	plan := res.(*ops.ExtUpdatePlan)
	if plan.Pinned != "" {
		fmt.Fprintf(e.Out, "nothing to update: %s is pinned to the commit %s. Use --ref REF to fetch another\n", id, render.Line(plan.Pinned))
		return &Changed{ID: id, Action: "updated"}, nil
	}
	if plan.Newest != "" {
		fmt.Fprintf(e.Out, "nothing to update: %s is at the newest tag %s\n", id, render.Line(plan.Newest))
		return &Changed{ID: id, Action: "updated"}, nil
	}
	c := plan.Consent
	if plan.Tag != "" && c.OK && !e.JSON {
		fmt.Fprintf(e.Out, "Updating to the newest tag %s\n", render.Line(plan.Tag))
	}
	return consentAndUpdate(e, r, c, func(e *cli.Env) (*Changed, error) {
		// the consent was given here: the id typed, or --allow-root-equivalent
		return updateStaged(ctx, e, ops.ExtUpdateArgs{ID: id, Step: ops.StepApply, Digest: plan.Digest, AllowRootEquivalent: true, Set: r.set},
			c.Version)
	})
}

// updateStaged swaps the staged tree in through ext.update's apply (adminfiles lock, then apply lock), with the options
// set and new requirements added. An apply that does not start puts the file and both trees back; once it ran the old
// tree is deleted (a failure leaves the record failed: the next apply resumes). version is the new tree's, when the
// consent said it.
func updateStaged(ctx context.Context, e *cli.Env, args ops.ExtUpdateArgs, version string) (*Changed, error) {
	id := args.ID
	before, err := view(ctx, e)
	if err != nil {
		return nil, err
	}
	old, err := before.Updatable(id)
	if err != nil {
		return nil, cliError(err)
	}
	what := id
	if version != "" {
		what = fmt.Sprintf("%s %s -> %s", id, old.Version, version)
	}
	applied, err := opverb.Applying(ctx, e, opverb.StepWords{Running: "Updating " + what, Done: "Updated " + what, Failed: id + " was not updated"}, do, "ext.update", args)
	if applied == nil {
		return nil, err
	}
	after, aerr := view(ctx, e)
	if aerr == nil && after.Cat[id] != nil {
		version = after.Cat[id].Version
	}
	also := configured(ctx, e, before, id)
	if len(also) > 0 {
		fmt.Fprintf(e.Logged().Out, "%s %s requires %s, so abox added it to %s\n", id, version, strings.Join(also, ", "), before.File)
	}
	// another extension's failure leaves this update applied: the error names that one and its way out
	if err != nil && (len(applied.ExtensionsFailed) == 0 || slices.Contains(applied.ExtensionsFailed, id)) {
		fmt.Fprintf(e.Err, "abox: %s's new tree is kept, but it was not applied. Run sudo abox config sync to try again\n", id)
	}
	if err != nil {
		return nil, err
	}
	return &Changed{ID: id, Action: "updated", Also: also, Applied: true}, nil
}

func clientUpdateFrom(ctx context.Context, e *cli.Env, client *remote.Client, r *updateRequest, id string) (cli.Result, error) {
	b, err := client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	q, done := e.Quiet()
	c, err := clientStage(ctx, q, client, b, r.from, r.path, r.set, id)
	if c == nil {
		return nil, done(err)
	}
	res, err := consentAndUpdate(q, r, c, clientInstall(ctx, client, b, "update", c, r.set))
	return res, done(err)
}

// checkResult: `ext update --check`, one line each.
type checkResult struct{ *ops.ExtUpdateCheck }

func (r checkResult) Human(w io.Writer, _ *render.Renderer) {
	if len(r.Extensions) == 0 {
		fmt.Fprintln(w, "no outside extension is on a version tag, so there is no newer tag to look for")
	}
	for _, x := range r.Extensions {
		fmt.Fprintln(w, render.Line(x.Line()))
	}
}

func checkTags(ctx context.Context, e *cli.Env, id string) (cli.Result, error) {
	var res any
	err := opverb.Waiting(e, "Reading the tags", func() (err error) {
		res, err = do(ctx, e.Logged(), "ext.update", ops.ExtUpdateArgs{ID: id, Step: ops.StepCheck})
		return err
	})
	if err != nil {
		return nil, err
	}
	return checkResult{res.(*ops.ExtUpdateCheck)}, nil
}
