package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/session"
)

// Opened: what every harness's session gets once the folder is ready.
type Opened struct {
	Dev        box.DevAccount
	Unit       string   // the unit's name
	Folder     string   // the unit's session folder
	Start      string   // the folder the harness starts in: a named member's, else Folder
	Args       []string // the harness's own flags, as typed
	Term       session.Term
	Paths      box.Paths
	AgentsHome string
	AdminHome  string
	Environ    []string // ext.DevEnviron's PATH and env
}

// dir: the harness's working directory (Start, else Folder).
func (o Opened) dir() string {
	if o.Start != "" {
		return o.Start
	}
	return o.Folder
}

// Cost: a session's cost. Known false: not reported; Note: words shown instead (e.g. "covered by the subscription").
type Cost struct {
	USD   float64
	Known bool
	Note  string
}

// AuditOp: the audit trail's name for a session.
const AuditOp = "session.open"

func init() { Open = open }

// open: an installed harness with a model (the default or one beside it), the person's account, the unit (the picker
// when none is given), its folder, the harness's session on this terminal, then its cost printed and audited. The
// harness's exit code is the verb's.
func open(ctx context.Context, e *cli.Env, r OpenRequest) error {
	f, err := loadFacts(ctx, e)
	if err != nil {
		return err
	}
	if err := f.usable(r.Harness); err != nil {
		return err
	}
	m := f.Cat[r.Harness]
	if m.HarnessProfile() == nil || m.HarnessProfile().Session == nil {
		return fmt.Errorf("abox sessions for %s are not built yet", f.name(r.Harness))
	}
	if !f.DevRecorded {
		return fmt.Errorf("the person's account %s is missing. Run sudo abox upgrade to make it", f.Dev.User)
	}
	unit := r.Unit
	if unit == "" {
		if unit, err = pick(ctx, e, f, f.verbOf(r.Harness)); err != nil {
			return err
		}
	} else if _, ok := f.Config.SessionUnitOf(unit); !ok {
		return unknownUnit(unit, f.Config)
	}
	prep, err := prepare(ctx, e, f.Paths, unit, f.verbOf(r.Harness))
	if err != nil {
		return err
	}
	name := prep.Unit
	o := Opened{Dev: f.Dev, Unit: name, Folder: prep.Folder, Start: prep.Start, Args: r.Args, Paths: f.Paths,
		AgentsHome: f.AgentsHome, AdminHome: f.AdminHome, Environ: f.Environ,
		Term: session.Term{Term: e.Getenv("TERM"), ColorTerm: e.Getenv("COLORTERM"), Lang: e.Getenv("LANG")}}
	start := e.Now()
	code, cost, err := openSession(ctx, e, o, m, f.name(r.Harness))
	took := e.Now().Sub(start)
	if err == nil && code != 0 {
		err = &flow.ExitError{Code: harnessExit(code), Err: fmt.Errorf("%s exited with status %d", tuiName(r.Harness), code)}
	}
	var exit *flow.ExitError
	if err == nil || errors.As(err, &exit) {
		fmt.Fprintln(e.Out, CostLine(cost))
		fmt.Fprintln(e.Out, ContinueLine(e, f.verbOf(r.Harness), unit))
	}
	ops.AuditWrite(ctx, &e.Env, AuditOp, auditArgs(name, r.Harness, cost, took), err, took)
	if exit != nil {
		return &flow.ExitError{Code: exit.Code} // the harness said why on its own screen
	}
	return err
}

// harnessExit: the harness's exit status as the verb's, but 75 (NoIdentityCode) is the prepare's refusal alone: a
// client that saw it would send the identity and open the session again after the person left it, so it goes on as 1.
func harnessExit(code int) int {
	if code == NoIdentityCode {
		return 1
	}
	return code
}

// ContinueLine: how to take the session up again, the harnesses' own continue flag (-c) after the verb and the unit;
// from a client, its own command for this box (abox -b BOX).
func ContinueLine(e *cli.Env, verb, unit string) string {
	prefix := "abox "
	if e.ClientBox != "" {
		prefix = render.ClientHint(e.ClientBox, false)
	}
	return "Continue with " + prefix + strings.TrimSpace(verb+" "+unit) + " -c"
}

// CostLine: the line printed when a session ends.
func CostLine(c Cost) string {
	switch {
	case c.Note != "":
		return "This session's cost is " + c.Note + "."
	case !c.Known:
		return "This session's cost was not reported."
	case c.USD < 0.005:
		return "This session cost less than $0.01."
	}
	return fmt.Sprintf("This session cost $%.2f.", c.USD)
}

// auditArgs: the unit, the harness, the cost (cost_usd, or unpriced) and the seconds. Never an identity or a secret.
func auditArgs(unit, harness string, c Cost, took time.Duration) map[string]any {
	out := map[string]any{"unit": unit, "harness": harness, "seconds": int64(took.Seconds())}
	if c.Known && c.Note == "" {
		out["cost_usd"] = c.USD
	} else {
		out["unpriced"] = true
	}
	return out
}
