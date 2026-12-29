package extcmd

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// `ext add`: a catalog extension by id, or one from outside (--from a folder, zip or public git URL) that the box
// stages, the admin approves (default no) and `ext add ID --staged HEX` installs. A client checks the tree, sends it to
// the box's hidden `ext stage`, draws the consent and, on yes, calls `--staged`.

type addRequest struct {
	set       []string
	yes       bool
	allowRoot bool
	from      string
	path      string
	digest    string
	staged    string
	model     string
}

func (r *addRequest) words(id string) []string {
	var out []string
	if id != "" { // none: the box asks which
		out = append(out, id)
	}
	for _, kv := range r.set {
		out = append(out, "--set", kv)
	}
	if r.model != "" {
		out = append(out, "--model", r.model)
	}
	if r.yes {
		out = append(out, "--yes")
	}
	if r.allowRoot {
		out = append(out, allowRootFlag)
	}
	if r.digest != "" {
		out = append(out, "--digest", r.digest)
	}
	if r.staged != "" {
		out = append(out, "--staged", r.staged)
	}
	return out
}

var needDigest = flow.Usagef("an outside extension needs --digest with --yes. Run abox ext validate to print it")

// A root-equivalent outside tree is approved by typing its id, or --yes with --allow-root-equivalent.
const allowRootFlag = "--allow-root-equivalent"

const allowRootUsage = "with --yes: approve a root-equivalent extension"

func rootRefused(id string) error {
	return flow.Usagef("%s is root-equivalent, so --yes needs %s too. Its consent explains why", render.Line(id), allowRootFlag)
}

func stagedDigest(digest, staged string) error {
	return flow.Usagef("--digest %s does not match the staged tree's digest sha256:%s", digest, staged)
}

func (r *addRequest) check(e *cli.Env, args []string) error {
	switch {
	case r.path != "" && r.from == "":
		return flow.Usagef("--path needs --from URL. It names the folder in the repository that holds the extension")
	case r.from != "" && len(args) != 0:
		return flow.Usagef("ext add --from takes no id, because the extension's manifest names it")
	case r.from == "" && len(args) != 1:
		return flow.Usagef("ext add takes one extension's id, or --from SOURCE")
	case r.from != "" && r.staged != "":
		return flow.Usagef("--staged installs a tree that is already staged, so it does not take --from")
	case r.staged != "" && !r.yes:
		return flow.Usagef("ext add --staged needs --yes, because the consent was already given")
	case r.staged != "" && extflow.StagedHex(r.staged) != nil:
		return cliError(extflow.StagedHex(r.staged))
	case r.staged != "" && r.digest != "" && r.digest != "sha256:"+r.staged:
		return stagedDigest(r.digest, r.staged)
	case r.from != "" && r.yes && r.digest == "":
		return needDigest
	case e.JSON && !r.yes && r.from == "":
		return flow.Usagef("ext add --json needs --yes, because --json asks no questions")
	case r.model != "" && (r.from != "" || r.staged != ""):
		return flow.Usagef("--model is for a harness added by its id")
	case r.model != "" && !box.ModelRefOK(r.model):
		return flow.Usagef("--model is provider/model or provider/model#variant")
	}
	return nil
}

func addCommand(client *remote.Client) *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "add"},
		Args:    "[ID]",
		Summary: "add an extension and apply it",
		Long:    "Shows the plan and asks first; for an outside extension (--from), also what runs as root.",
		Examples: []string{
			"abox ext add hindsight --set ports.ui=9998",
			"abox ext add --from https://example.com/me/ext.git@v1.2.0 --yes --digest sha256:…",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(fs *flag.FlagSet, r *addRequest) {
		fs.Func("set", "set an option, `KEY=VALUE` (repeatable)", func(s string) error {
			r.set = append(r.set, s)
			return nil
		})
		fs.BoolVar(&r.yes, "yes", false, "apply without asking (with --from, it needs --digest)")
		fs.StringVar(&r.model, "model", "", "a harness's default model, `REF`")
		fs.BoolVar(&r.allowRoot, strings.TrimPrefix(allowRootFlag, "--"), false, allowRootUsage)
		fs.StringVar(&r.from, "from", "", "an outside extension: a `SOURCE` folder, zip or https git URL[@REF]")
		fs.StringVar(&r.path, "path", "", "with a git URL: the folder `DIR` that holds the extension")
		fs.StringVar(&r.digest, "digest", "", "the `DIGEST` the outside extension must have (abox ext validate prints it)")
		fs.StringVar(&r.staged, "staged", "", cli.HiddenFlag+"install the tree the box staged as `HEX` (what a client's --from calls)")
	}, func(ctx context.Context, e *cli.Env, r *addRequest, args []string) (cli.Result, error) {
		// no ID on a terminal: the choice (checked as if one were given, so a wrong option fails first)
		asking := len(args) == 0 && r.from == "" && r.staged == "" && cli.CanAsk(e)
		if asking {
			args = []string{""}
		}
		if err := r.check(e, args); err != nil {
			return nil, err
		}
		if e.BoxName != "" {
			if client == nil {
				return nil, errors.New("this build cannot reach boxes")
			}
			if r.from != "" {
				return clientAddFrom(ctx, e, client, r)
			}
			return nil, forward(ctx, e, client, "add", r.words(args[0]))
		}
		if err := e.Require(cli.NeedRoot, "ext add"); err != nil {
			return nil, err
		}
		if asking {
			id, err := chosen(ctx, e, nil, nil, addable)
			if err != nil {
				return nil, err
			}
			args = []string{id}
		}
		q, done := e.Quiet()
		var res cli.Result
		var err error
		switch {
		case r.from != "":
			res, err = boxAddFrom(ctx, q, r)
		case r.staged != "":
			var changed *Changed
			changed, err = addStaged(ctx, q, ops.ExtStageArgs{ID: args[0], Step: ops.StepApply, Digest: "sha256:" + r.staged,
				Unplanned: true, AllowRootEquivalent: r.allowRoot, Set: r.set})
			if changed != nil {
				res = changed
			}
		default:
			res, err = addByID(ctx, q, r, args[0])
		}
		return res, done(err)
	})
}

type Staged extflow.Consent

// withoutIconData: c as the CLI prints it in --json, the icon's path and size without its data URL (up to 87 KB a
// person never reads; the web's consent reads it from the ops' answers). c itself is left as it is.
func withoutIconData(c *extflow.Consent) *extflow.Consent {
	if c == nil || c.Icon == nil || c.Icon.Data == "" {
		return c
	}
	out, icon := *c, *c.Icon
	icon.Data = ""
	out.Icon = &icon
	return &out
}

func (s *Staged) Human(w io.Writer, _ *render.Renderer) {
	if !s.OK {
		for _, p := range s.Problems {
			fmt.Fprintln(w, render.Line(p))
		}
		return
	}
	extflow.DrawConsent(w, (*extflow.Consent)(s))
}

type AddedFrom struct {
	*extflow.Consent
	Added *Changed `json:"added,omitempty"`
}

func (*AddedFrom) Human(io.Writer, *render.Renderer) {}

type asking struct {
	question string
	typed    string
	done     string
}

var (
	installing = asking{"Install %s? [y/N] ", "Type the extension's id (%s) to add it: ", "added"}
	updating   = asking{"Update %s? [y/N] ", "Type the extension's id (%s) to update it: ", "updated"}
)

func consentAndAdd(e *cli.Env, r *addRequest, c *extflow.Consent, add func(e *cli.Env) (*Changed, error)) (cli.Result, error) {
	return consentAnd(e, r.yes, r.allowRoot, r.digest, c, installing, add, func(c *extflow.Consent, ch *Changed) cli.Result {
		return &AddedFrom{Consent: c, Added: ch}
	})
}

// A refusal exits 1; yes needs c's digest (and allowRoot when root-equivalent); --json acts only with yes.
func consentAnd(e *cli.Env, yes, allowRoot bool, digest string, c *extflow.Consent, a asking, do func(e *cli.Env) (*Changed, error),
	wrap func(*extflow.Consent, *Changed) cli.Result) (cli.Result, error) {
	if !c.OK {
		return nil, printed(e, (*Staged)(c))
	}
	if digest != "" && digest != c.Digest {
		return nil, fmt.Errorf("the tree's digest is %s, not %s, so nothing was %s", c.Digest, digest, a.done)
	}
	if yes && c.RootEquivalent() && !allowRoot {
		return nil, rootRefused(c.ID)
	}
	if e.JSON {
		if !yes {
			return wrap(withoutIconData(c), nil), nil
		}
		changed, err := do(e)
		if err != nil {
			return nil, err
		}
		return wrap(withoutIconData(c), changed), nil
	}
	extflow.DrawConsent(e.Out, c)
	if c.Plan != nil && !c.Plan.Valid {
		return nil, fmt.Errorf("nothing was %s because the configuration would not be valid with %s. Set the options it needs with --set KEY=VALUE", a.done, c.ID)
	}
	if !yes {
		ok, err := askConsent(e, a, c.ID, c.RootEquivalent())
		if !ok {
			return nil, err
		}
	}
	changed, err := do(e)
	if changed == nil {
		return nil, err
	}
	return changed, err
}

// askConsent: y or yes; for a root-equivalent tree its id and only its id.
func askConsent(e *cli.Env, a asking, id string, root bool) (bool, error) {
	question := a.question
	if root {
		question = a.typed
	}
	answer, err := e.Prompt.Ask(fmt.Sprintf(question, render.Line(id)))
	if err != nil {
		if errors.Is(err, sys.ErrInterrupted) {
			fmt.Fprintf(e.Err, "nothing was %s\n", a.done)
			return false, flow.Exit(130)
		}
		return false, err
	}
	switch s := strings.TrimSpace(answer); {
	case root && s != id:
		fmt.Fprintf(e.Out, "that is not the extension's id, so nothing was %s\n", a.done)
		return false, nil
	case !root && !flow.Yes(s, false):
		fmt.Fprintf(e.Out, "nothing was %s\n", a.done)
		return false, nil
	}
	return true, nil
}

func boxAddFrom(ctx context.Context, e *cli.Env, r *addRequest) (cli.Result, error) {
	var plan *ops.ExtStagePlan
	err := opverb.Waiting(e, "Checking "+r.from, func() (err error) {
		plan, err = stage(ctx, e.Logged(), ops.ExtStageArgs{From: r.from, Path: r.path, Set: r.set})
		return err
	})
	if err != nil {
		return nil, err
	}
	c := plan.Consent
	return consentAndAdd(e, r, c, func(e *cli.Env) (*Changed, error) {
		// the consent was given here: the id typed, or --allow-root-equivalent
		return addStaged(ctx, e, ops.ExtStageArgs{ID: c.ID, Step: ops.StepApply, Digest: plan.Digest, AllowRootEquivalent: true, Set: r.set})
	})
}

// stage runs ext.stage's plan step: the consent, and the digest its apply takes.
func stage(ctx context.Context, e *cli.Env, args ops.ExtStageArgs) (*ops.ExtStagePlan, error) {
	args.Step = ops.StepPlan
	res, err := do(ctx, e, "ext.stage", args)
	if err != nil {
		return nil, err
	}
	return res.(*ops.ExtStagePlan), nil
}

// addStaged installs the staged tree as one step: an apply that never starts puts file and tree back; one failing midway
// keeps both (resumes).
func addStaged(ctx context.Context, e *cli.Env, args ops.ExtStageArgs) (*Changed, error) {
	before, err := view(ctx, e)
	if err != nil {
		return nil, err
	}
	applied, err := opverb.Applying(ctx, e, opverb.StepWords{Running: "Installing " + args.ID, Done: "Installed " + args.ID, Failed: args.ID + " was not installed"},
		do, "ext.stage", args)
	if applied == nil {
		return nil, err
	}
	also := configured(ctx, e, before, args.ID)
	if len(also) > 0 {
		fmt.Fprintf(e.Logged().Out, "added %s to %s, with %s, which %s requires\n", args.ID, before.File, strings.Join(also, ", "), args.ID)
	} else {
		fmt.Fprintf(e.Logged().Out, "added %s to %s\n", args.ID, before.File)
	}
	if err != nil {
		fmt.Fprintf(e.Err, "abox: %s stays in %s. Run sudo abox config sync to try again\n", args.ID, before.File)
		return nil, err
	}
	return &Changed{ID: args.ID, Action: "added", Also: also, Applied: true}, nil
}

// An outside one the admin's file lost (its tree kept) is shown on the consent screen again; --yes needs its digest.
func addByID(ctx context.Context, e *cli.Env, r *addRequest, id string) (cli.Result, error) {
	v, err := view(ctx, e)
	if err != nil {
		return nil, err
	}
	m, err := known(v, "add", id)
	if err != nil {
		return nil, err
	}
	readd := m.Origin == ext.OriginOutside && !v.Config[id]
	if m.Origin == ext.OriginOutside {
		if src := m.Source; r.digest != "" && src != nil && r.digest != src.Digest {
			return nil, fmt.Errorf("the tree's digest is %s, not %s, so nothing was added", src.Digest, r.digest)
		}
		if readd && r.yes && r.digest == "" {
			return nil, needDigest
		}
	}
	model, err := harnessModel(ctx, e, r, v, id)
	if err != nil {
		return nil, err
	}
	args := func(step, digest string) any {
		return ops.ExtAddArgs{ID: id, Step: step, Digest: digest, Set: r.set, AllowRootEquivalent: readd, Model: model}
	}
	var p *ops.Planned
	err = opverb.Waiting(e, "Planning the change", func() (err error) {
		p, err = planOf(ctx, e, "ext.add", args)
		return err
	})
	if err != nil {
		return nil, err
	}
	if c := p.Consent; readd && c != nil {
		if r.yes && c.RootEquivalent() && !r.allowRoot {
			return nil, rootRefused(id)
		}
		if !r.yes {
			extflow.DrawConsent(e.Out, c)
			if ok, err := askConsent(e, installing, id, c.RootEquivalent()); !ok {
				return nil, err
			}
		}
	}
	also := requiredWith(v, id)
	say := opverb.Told(e, !r.yes).Out
	switch {
	case v.Config[id]:
		fmt.Fprintf(say, "%s is in %s\n", id, v.File)
	case len(also) > 0:
		fmt.Fprintf(say, "adding %s to %s, with %s, which %s requires\n", id, v.File, strings.Join(also, ", "), id)
	default:
		fmt.Fprintf(say, "adding %s to %s\n", id, v.File)
	}
	res, err := applyPlanned(ctx, e, "ext.add", args, p, r.yes, applyQuestion(fmt.Sprintf("nothing was added. %s did not change", v.File)),
		fmt.Sprintf("%s stays in %s. Run sudo abox config sync to try again", id, v.File))
	if err != nil {
		return nil, err
	}
	c := &Changed{ID: id, Action: "added", Also: also, Applied: res != nil && res.Applied}
	if res != nil {
		c.NotConnected = res.NotConnected
	}
	return c, nil
}

// the tree is checked here (a bad source fails before SSH); the sudo password typed once serves both calls.
func clientAddFrom(ctx context.Context, e *cli.Env, client *remote.Client, r *addRequest) (cli.Result, error) {
	b, err := client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	q, done := e.Quiet()
	c, err := clientStage(ctx, q, client, b, r.from, r.path, r.set, "")
	if c == nil {
		return nil, done(err)
	}
	res, err := consentAndAdd(q, r, c, clientInstall(ctx, client, b, "add", c, r.set))
	return res, done(err)
}

func clientStage(ctx context.Context, e *cli.Env, client *remote.Client, b remote.Box, from, path string, set []string,
	forID string) (*extflow.Consent, error) {
	sending, refused, err := extflow.ToSend(ctx, e.Session, from, path, set, forID)
	switch {
	case err != nil:
		return nil, err
	case refused != nil:
		return nil, printed(e, (*Validated)(refused))
	}
	fmt.Fprintf(e.Err, "abox: sending %s (%d files, %d KiB packed) to %s ...\n", sending.Location, sending.Files, (len(sending.Packed)+1023)/1024, b.Name)
	out, err := client.Exec(ctx, e.Session, remote.Request{From: e, Box: b, Verb: []string{"ext", "stage"}, Args: sending.Args,
		Mode: remote.ModeDecode, Root: true, Stdin: bytes.NewReader(sending.Packed)})
	raw := out.Stdout
	if err != nil {
		var re *remote.RemoteError
		if !errors.As(err, &re) || len(re.Stdout) == 0 {
			return nil, flow.WithExitCode(err)
		}
		raw = re.Stdout
	}
	return sending.Received(raw)
}

func clientInstall(ctx context.Context, client *remote.Client, b remote.Box, verb string, c *extflow.Consent,
	set []string) func(e *cli.Env) (*Changed, error) {
	return func(e *cli.Env) (*Changed, error) {
		args := []string{c.ID, "--staged", c.Staged, "--yes"}
		if c.RootEquivalent() { // its consent was given here: the id typed, or --allow-root-equivalent
			args = append(args, allowRootFlag)
		}
		for _, kv := range set {
			args = append(args, "--set", kv)
		}
		req := remote.Request{From: e, Box: b, Verb: []string{"ext", verb}, Args: args, Mode: remote.ModePassthrough, Root: true}
		if !e.JSON { // the box says its steps and its summary (sudo's password, if asked, was typed for the stage)
			err := opverb.Waiting(e, "Installing on "+b.Name, func() error {
				_, err := client.Exec(ctx, e.Session, req)
				return err
			})
			return nil, flow.WithExitCode(err)
		}
		return opverb.BoxAnswer[Changed](ctx, e, client, req)
	}
}
