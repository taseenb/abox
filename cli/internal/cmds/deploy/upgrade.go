package deploy

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/testhooks"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/life"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

type upgradeRequest struct {
	sourceFlags
	dryRun, yes bool
}

func (d *deploy) upgradeCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:     []string{"upgrade"},
		Summary:  "upgrade the box, rolled back if it fails",
		Long:     "Shows the plan and asks first. The rollback's data is in /var/lib/abox/upgrades.",
		Examples: []string{"abox -b my-box upgrade --release 1.0.0"},
		Where:    cli.OnBox,
		Remote:   cli.RemoteLocal,
		NoJSON:   true,
		// on a box with no box chosen, `sudo abox upgrade --source DIR` is the box's own upgrade
		BoxForm: true,
		// the box's upgrade shows its steps: a client's terminal draws them
		Progress: true,
	}, func(fs *flag.FlagSet, r *upgradeRequest) {
		r.sourceFlags.declare(fs, "")
		fs.BoolVar(&r.dryRun, "dry-run", false, "show the box's plan only")
		fs.BoolVar(&r.yes, "yes", false, "do not ask")
	}, d.runUpgrade)
}

func (d *deploy) runUpgrade(ctx context.Context, e *cli.Env, r *upgradeRequest, args []string) (cli.Result, error) {
	if len(args) > 0 {
		return nil, flow.Usagef("upgrade takes no arguments, got %q", args[0])
	}
	if e.BoxName == "" {
		return boxUpgrade(ctx, e, r)
	}
	if err := r.sourceFlags.check(); err != nil {
		return nil, err
	}
	if !r.yes && !r.dryRun && e.Getenv("ABOX_NON_INTERACTIVE") == "1" {
		return nil, errors.New("upgrade asks for confirmation, and prompts are off (ABOX_NON_INTERACTIVE=1). Pass --yes, or --dry-run to see only the plan")
	}
	return d.upgradeBox(ctx, e, upgradeOpts{src: r.sourceFlags, dryRun: r.dryRun, yes: r.yes})
}

// UpgradeBox upgrades the chosen box for `abox update` (cmds/self gets it via cmd/abox: groups never import groups).
func UpgradeBox(client *remote.Client) func(ctx context.Context, e *cli.Env, to remote.UpgradeTo) (cli.Result, error) {
	d := &deploy{client: client}
	return func(ctx context.Context, e *cli.Env, to remote.UpgradeTo) (cli.Result, error) {
		return d.upgradeBox(ctx, e, upgradeOpts{src: sourceFlags{release: to.Version, reader: to.Reader}, dryRun: to.DryRun, yes: to.Yes, leaveSame: true,
			refuseOld: true})
	}
}

type upgradeOpts struct {
	src         sourceFlags
	dryRun, yes bool
	// leaveSame: a box already on the release is left alone (`upgrade --release` sends it again)
	leaveSame bool
	// refuseOld: a box older than the releases this one updates from is refused first (life.RefuseTooOld)
	refuseOld bool
}

// upgradeBox upgrades the chosen box, one step at a time.
func (d *deploy) upgradeBox(ctx context.Context, e *cli.Env, o upgradeOpts) (cli.Result, error) {
	box, err := d.client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	q, done := e.Quiet()
	res, err := d.upgradeSteps(ctx, q, e, box, o)
	return res, done(err)
}

// upgradeSteps: the box checked and the release sent as steps (e quiet); the box's plan shown whole before the question
// (sudo's password, when the box asks for one, typed before a spinner runs); the box's upgrade showing its own steps,
// drawn on this terminal (raw: e before quiet, so the box gets --client-term), and its own summary.
func (d *deploy) upgradeSteps(ctx context.Context, e, raw *cli.Env, box remote.Box, o upgradeOpts) (cli.Result, error) {
	var p remote.Platform
	var err error
	e.Step("Checking "+box.Name, func() (bool, string) {
		if p, err = d.client.Preflight(ctx, e.Session, box); err != nil {
			return false, "Could not check " + box.Name
		}
		return true, "Checked " + box.Name + " · " + installed(p)
	})
	if err != nil {
		return nil, flow.WithExitCode(err)
	}
	if err := refuseHost(p, box.Name, false); err != nil {
		return nil, err
	}
	if !p.AboxInstalled {
		return nil, fmt.Errorf("abox is not installed on %s. Install it with abox install %s", box.Name, box.Dest)
	}
	from := "an unknown version"
	if p.AboxVersion != "" {
		from = "abox " + p.AboxVersion
	}
	if o.leaveSame && p.AboxVersion != "" && p.AboxVersion == strings.TrimPrefix(o.src.release, "v") {
		return cli.Say("%s already runs abox %s: nothing was changed there", box.Name, p.AboxVersion), nil
	}
	if o.refuseOld {
		installed := p.AboxVersion
		if installed == "" {
			installed = "unknown"
		}
		if err := life.RefuseTooOld(installed); err != nil {
			return nil, err
		}
	}

	tree, err := o.src.tree(ctx, e, p.Arch)
	if err != nil {
		return nil, err
	}
	var dir string
	e.Step("Sending abox "+tree.Version+" to "+box.Name, func() (bool, string) {
		if dir, err = d.client.Stage(ctx, e.Session, box, tree); err != nil {
			return false, "abox " + tree.Version + " was not sent to " + box.Name
		}
		return true, fmt.Sprintf("Sent abox %s to %s · %s", tree.Version, box.Name, sizeOf(tree))
	})
	if err != nil {
		return nil, flow.WithExitCode(err)
	}
	keep := false
	defer func() {
		if !keep {
			d.unstage(ctx, e, box, dir)
		}
	}()

	plan := remote.Request{From: e, Box: box, Verb: []string{"upgrade"}, Args: []string{"--source", dir, "--dry-run"}, Mode: remote.ModePassthrough, Root: true}
	if err := d.relay(ctx, e, plan, false); err != nil {
		return nil, flow.WithExitCode(err)
	}
	if o.dryRun {
		return cli.Say("nothing was changed on %s. Run the same command without --dry-run to upgrade it", box.Name), nil
	}

	if !o.yes {
		answer, err := e.Prompt.Ask(fmt.Sprintf("Upgrade %s from %s to abox %s? [y/N] ", box.Name, from, tree.Version))
		switch {
		case errors.Is(err, sys.ErrInterrupted):
			return nil, flow.Exit(130)
		case errors.Is(err, sys.ErrNoTerminal):
			return nil, errors.New("upgrade asks for confirmation, and there is no terminal. Pass --yes")
		case errors.Is(err, sys.ErrNoInput):
			return nil, errors.New("no answer was given, so nothing was upgraded")
		case err != nil:
			return nil, err
		case !flow.Yes(answer, false):
			return nil, fmt.Errorf("not upgraded. %s was not changed", box.Name)
		}
	}

	run := remote.Request{From: raw, Box: box, Verb: []string{"upgrade"}, Args: []string{"--source", dir}, Mode: remote.ModePassthrough, Root: true}
	if err := d.relay(ctx, raw, run, true); err != nil {
		if ended(err) {
			keep = true
			return nil, cutOff(e, "the upgrade", box.Name, dir, "Check it with: abox -b "+box.Name+" status and abox -b "+box.Name+" doctor before removing "+dir+".", err)
		}
		e.DropDetails() // the box said its failure; what this machine held (the release it sent) does not explain it
		return nil, flow.WithExitCode(err)
	}
	return nil, nil
}

// installed: which abox the box runs, as its check said.
func installed(p remote.Platform) string {
	switch {
	case !p.AboxInstalled:
		return "no abox"
	case p.AboxVersion == "":
		return "abox of an unknown version"
	}
	return "abox " + p.AboxVersion
}

// relay runs req with the box's hints (`sudo abox VERB`) in this machine's form; interactive output goes out as is.
// planned: the box's plan was shown a moment before, so what the upgrade says again of it is not (planSaid).
func (d *deploy) relay(ctx context.Context, e *cli.Env, req remote.Request, planned bool) error {
	s := e.Session
	if req.Mode == remote.ModePassthrough {
		var done func()
		s, done = e.RelayHints(req.Box.Name, true)
		defer done()
	}
	if planned {
		said := &planSaid{w: s.Out}
		s.Out = said
		defer func() { _ = said.Close() }()
	}
	_, err := d.client.Exec(ctx, s, req)
	return err
}

// planSaid is the box's upgrade's output after its plan: the upgrade runs the preflight the plan ran a moment before,
// whose line ("✓ Preflight · 17 ok") and warning rows under it the plan showed, so they are dropped there, once; every
// other line passes as it comes. An output whose first line is something else (-v's details) passes whole.
type planSaid struct {
	w       io.Writer
	line    []byte
	dropped bool // the preflight's line was dropped: its rows follow
	passing bool
}

func (p *planSaid) Write(b []byte) (int, error) {
	n := len(b)
	for len(b) > 0 && !p.passing {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			p.line = append(p.line, b...)
			return n, nil
		}
		line := append(p.line, b[:i+1]...)
		p.line, b = nil, b[i+1:]
		text := string(line)
		switch {
		case !p.dropped && strings.HasPrefix(text, "✓ Preflight"):
			p.dropped = true
		case p.dropped && strings.HasPrefix(strings.TrimSpace(text), "[warn]"):
		default:
			p.passing = true
			if _, err := p.w.Write(line); err != nil {
				return n, err
			}
		}
	}
	if len(b) > 0 {
		if _, err := p.w.Write(b); err != nil {
			return n, err
		}
	}
	return n, nil
}

// Close writes what is held of a line without its end.
func (p *planSaid) Close() error {
	if len(p.line) == 0 {
		return nil
	}
	_, err := p.w.Write(p.line)
	p.line = nil
	return err
}

// hintFor: hint, or `abox -b BOX ` when the result was built without one.
func hintFor(hint, box string) string {
	if hint == "" {
		return render.ClientHint(box, false)
	}
	return hint
}

// boxUpgrade is the box's own `sudo abox upgrade --source DIR`; --release and --yes are the client's.
func boxUpgrade(ctx context.Context, e *cli.Env, r *upgradeRequest) (cli.Result, error) {
	switch {
	case r.release != "":
		return nil, flow.Usagef("--release works only on a client (abox -b BOX upgrade --release VERSION). On the box, run sudo abox upgrade --source DIR [--dry-run]")
	case r.yes:
		return nil, flow.Usagef("--yes works only on a client. On the box, run sudo abox upgrade --source DIR [--dry-run]")
	case r.source == "":
		return nil, flow.Usagef("upgrade on the box needs --source DIR, the folder of the new release")
	}
	if err := e.Require(cli.NeedRoot, "upgrade"); err != nil {
		return nil, err
	}
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return nil, err
	}
	exe := ""
	if e.Executable != nil {
		exe, _ = e.Executable()
	}
	// quiet: a line per phase, the details held (shown with -v or on a failure), everything in the upgrade's log
	q, done := e.Quiet()
	u := &life.Upgrade{Ctx: ctx, S: q.Session, P: p, Test: testhooks.Test(e.Getenv), Progress: q.Progress, Verbose: e.Verbose,
		Globals: e.Globals(e.ClientTerm, "")}
	err = u.Run(life.UpgradeRun{
		Exe: exe,
		Replace: func(h life.Handover) error {
			if err := e.ReplaceEnv(h.Program, h.Args, h.Env); err != nil {
				return fmt.Errorf("could not hand over to %s: %w", h.Args[0], err)
			}
			return nil
		},
	}, r.source, r.dryRun)
	// a failure says its failed step's last lines and its log itself; other errors say why in their words, which the
	// details held (the preflight's report, the phases' notes) do not explain
	if err = done(err); err != nil {
		e.DropDetails()
	}
	switch {
	case errors.Is(err, life.ErrReported):
		return nil, flow.Exit(1)
	case errors.Is(err, sys.ErrInterrupted): // a signal while it waited for apt or dpkg, said already
		return nil, flow.Exit(130)
	}
	return nil, err
}
