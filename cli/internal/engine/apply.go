package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/hostpkg"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

var ApplyLockWait = 60 * time.Second

// UseExtensions gives b the extensions' engine: its plan joins b's plan, its convergence b's apply. Engine commands
// (apt, hooks) run to their end whatever happens to ctx, and none starts after a signal: Ctrl-C never kills apt half way,
// and the interrupted extension stays failed for the next apply to resume.
func UseExtensions(ctx context.Context, b *apply.Box) {
	run := context.WithoutCancel(ctx)
	s := b.S
	s.Runner = sys.StopAfter{Runner: b.S.Runner, Stop: ctx}
	e := NewExtensions(run, b, &hostpkg.Packages{Ctx: run, S: s, P: b.P, Box: b, Inst: b.Instance,
		Test: testhooks.Test(b.S.Getenv)})
	e.S, e.Stop = s, ctx
	b.ExtensionsPlan = e.PlanChanges
	b.Extensions = e.Converge
	b.ExtensionsCheck = e.Refusals
}

// Apply holds the apply lock (or the one inherited from the upgrade's installer); dry takes none.
func Apply(ctx context.Context, b *apply.Box, source string, dry bool) error {
	if b.Extensions == nil {
		UseExtensions(ctx, b)
	}
	if dry {
		return b.Apply(source, true)
	}
	lock, err := sys.AcquireApplyLock(ctx, b.P.Etc, b.S.Getenv, ApplyLockWait)
	if err != nil {
		return err
	}
	defer lock.Release()
	return ApplyLocked(ctx, b, source)
}

// RestartOwed runs the restarts owed to the runs in flight under the apply lock (a concurrent apply decides itself).
// agentd's idle signal goes first, so the path unit does not start again while this waits for the lock.
func RestartOwed(ctx context.Context, b *apply.Box) error {
	b.ForgetIdle()
	lock, err := sys.AcquireApplyLock(ctx, b.P.Etc, b.S.Getenv, ApplyLockWait)
	if err != nil {
		return err
	}
	defer lock.Release()
	b.RestartOwedUnits()
	return nil
}

// ApplyLocked is Apply for a caller already holding the lock: a second acquire in one process would wait and fail
// after ApplyLockWait.
func ApplyLocked(ctx context.Context, b *apply.Box, source string) error {
	if b.Extensions == nil {
		UseExtensions(ctx, b)
	}
	return b.Apply(source, false)
}

func (e *Extensions) desiredFor(cfg *box.Config) (ext.Desired, error) {
	if e.Cat == nil {
		if err := e.Load(); err != nil {
			return nil, err
		}
	}
	e.cfg = cfg
	desired, problems := ext.DesiredOf(e.Cat, cfg)
	if problems != nil {
		for _, p := range problems {
			fmt.Fprintf(e.S.Err, "ERROR: %s\n", p)
		}
		return nil, apply.ErrSaid
	}
	return desired, nil
}

func (e *Extensions) Converge(cfg *box.Config) error {
	desired, err := e.desiredFor(cfg)
	if err != nil {
		return err
	}
	state, err := e.State()
	if err != nil {
		return err
	}
	if len(desired) == 0 && len(state) == 0 {
		return nil
	}
	return e.Apply(desired)
}

// PlanChanges lists the installs, updates and removals an apply of cfg makes (the apply itself uses Plan).
func (e *Extensions) PlanChanges(cfg *box.Config) ([]ext.Change, []string) {
	if e.Cat == nil {
		if err := e.Load(); err != nil {
			return nil, []string{err.Error()}
		}
	}
	e.cfg = cfg
	desired, problems := ext.DesiredOf(e.Cat, cfg)
	if problems != nil {
		return nil, problems
	}
	changes, err := e.Plan(desired)
	if err != nil {
		return nil, []string{"extensions: " + err.Error()}
	}
	return changes, nil
}
