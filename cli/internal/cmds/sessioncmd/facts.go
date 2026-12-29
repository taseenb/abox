package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// facts: what a session needs to know about the box before it opens.
type facts struct {
	Paths  box.Paths
	Active string // the box's harness id
	Cat    ext.Catalog
	Dev    box.DevAccount
	// DevRecorded: the instance manifest records the person's account (box.DevAccountRecorded's record).
	DevRecorded           bool
	Config                *box.Config
	Environ               []string // ext.DevEnviron's
	AgentsHome, AdminHome string
}

// loadFacts reads the box (a test's stands in).
var loadFacts = boxFacts

func boxFacts(ctx context.Context, e *cli.Env) (*facts, error) {
	p, err := e.BoxPaths(ctx, true)
	if err != nil {
		return nil, err
	}
	f := &facts{Paths: p, Active: apply.HarnessAt(e.Session.FS, p), AgentsHome: p.Home}
	f.Cat, _ = apply.Catalog(e.Session.FS, p.Tree, p)
	in, err := box.LoadInstance(e.Session.FS, p.Instance)
	if err != nil {
		in = nil
	}
	lookup := func(name string) (box.Account, bool) { return sys.LookupAccount(ctx, e.Runner, name) }
	f.Dev = box.DevAccountRecorded(in, p, e.Getenv, lookup)
	f.DevRecorded = in != nil && in.DevAccount.Name != "" && in.DevAccount.Home != ""
	var deployed bool
	if f.Config, deployed = apply.ConfigAt(e.Session.FS, p.ConfigDeployed); !deployed {
		return nil, errors.New("the box has no deployed configuration. Run sudo abox config sync to deploy it")
	}
	if in != nil {
		if state, err := ext.StateOf(in); err == nil {
			f.Environ = ext.DevEnviron(state, f.Dev, p.Tree)
		}
	}
	admin, err := e.Admin(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("could not find the admin's home, which the session hides: %w", err)
	}
	if admin.Home == "" {
		return nil, errors.New("could not find the admin's home, which the session hides")
	}
	f.AdminHome = admin.Home
	return f, nil
}

// name: a harness's display name (its id when the catalog has none).
func (f *facts) name(id string) string {
	if m := f.Cat[id]; m != nil && m.Name != "" {
		return m.Name
	}
	return id
}

// tuiName: the TUI the verb opens, as the verb's help names it (the release table's Name; the id when the table has
// none). name is the harness the box runs (the manifest's name), which may differ from the TUI's.
func tuiName(id string) string {
	if n := releaseHarness(id).Name; n != "" {
		return n
	}
	return id
}

// usable: a session may open on harness id when the box holds it (the default, or one installed beside it) and it has a
// default model (with none it runs nothing). A box with no harness, or without id, names the add.
func (f *facts) usable(id string) error {
	if f.Active == "" {
		return fmt.Errorf("This box has no harness. Run %sext add %s to add one", render.BoxHint, id)
	}
	if id == f.Active {
		return nil // the default always runs: harness default refuses one with no model
	}
	if f.Config == nil || f.Config.Extension(id) == nil {
		return fmt.Errorf("%s is not installed on this box. Run %sext add %s to add it", id, render.BoxHint, id)
	}
	if f.Config.ForHarness(id).Models.Default == "" {
		return fmt.Errorf("%s has no model, so it runs nothing. Run %smodel set --harness %s default PROVIDER/MODEL first",
			id, render.BoxHint, id)
	}
	return nil
}

// unknownUnit: a unit the configuration does not hold, the units it does listed as the picker's rows: the projects,
// then the repositories in none (a member is its project's row, never named beside it).
func unknownUnit(unit string, cfg *box.Config) error {
	units := box.UnitNames(cfg.UnitRows())
	if len(units) == 0 {
		return flow.Usagef("%q is neither a configured repository nor a project, and the box has none. Run %srepos add to add one", unit, render.BoxHint)
	}
	return flow.Usagef("%q is neither a configured repository nor a project. The box has %s", unit, strings.Join(units, ", "))
}

// noIdentity: the box's exit 75 (NoIdentityCode) for a first clone that needs the person's git identity. On the box's
// own terminal it says detail; for a client's session (--client-box) it says nothing: the client sends the identity and
// opens again, and words it itself when it cannot (clientRun).
func noIdentity(e *cli.Env, detail string) error {
	if e.ClientBox != "" {
		return flow.Exit(NoIdentityCode)
	}
	return &flow.ExitError{Code: NoIdentityCode, Err: errors.New(detail)}
}

// prepare makes the unit's session folder (session.prepare's code, here as root), verb the command the person ran:
// the folder, the one the harness starts in, the unit's name. What moved is printed, and the work left where it was is
// warned of.
var prepare = prepareFolder

func prepareFolder(ctx context.Context, e *cli.Env, p box.Paths, unit, verb string) (Prepared, error) {
	d := ops.CLIDeps(ctx, e.Session, p, e.Warnf)
	d.Env = &e.Env
	d.Wait = waitLine(e)
	res, err := ops.PrepareSession(ctx, d, ops.SessionPrepareArgs{Unit: unit, Verb: verb})
	if err != nil {
		var oe *ops.Error
		if errors.As(err, &oe) && oe.Detail != "" && errors.Is(err, ops.ErrNoIdentity) {
			return Prepared{}, noIdentity(e, oe.Detail)
		}
		if errors.As(err, &oe) && oe.Detail != "" {
			return Prepared{}, errors.New(oe.Detail)
		}
		return Prepared{}, err
	}
	sayPrepared(e, res)
	return Prepared{Folder: res.Folder, Start: res.Start, Unit: res.Unit}, nil
}

// waitLine: words shown while a wait runs, the CLI's step line on the person's terminal (relayed to a client's;
// nothing under --json); the func it returns ends it, leaving no line.
func waitLine(e *cli.Env) func(words string) func() {
	return func(words string) func() {
		steps := e.Steps()
		st := steps.Start(words)
		return func() { st.Stop(); steps.Close() }
	}
}

// sayPrepared prints each move, and warns of the work left where it was and of a folder left as it is.
func sayPrepared(e *cli.Env, res *ops.SessionPrepared) {
	for _, line := range res.Moved {
		fmt.Fprintln(e.Out, line)
	}
	for _, note := range res.Notes {
		e.Warnf("%s", note)
	}
	for _, folder := range res.Folders {
		if folder.Note != "" {
			e.Warnf("%s: %s", folder.Path, folder.Note)
		}
	}
}

// Prepared: the unit's session folder, the folder the harness starts in (a named member's, else Folder), its name.
type Prepared struct {
	Folder, Start, Unit string
}

// verbOf: the word the person runs for harness (its alias, else its id).
func (f *facts) verbOf(id string) string {
	if m := f.Cat[id]; m != nil && m.HarnessProfile().Alias != "" {
		return m.HarnessProfile().Alias
	}
	return id
}
