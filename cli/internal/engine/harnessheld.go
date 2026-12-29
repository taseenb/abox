package engine

import (
	"context"
	"fmt"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/session"
	"github.com/taseenb/abox/cli/internal/sys"
)

// HarnessHeld: why harness id may not be removed now ("" when it may): a run on it, in flight or waiting for a slot
// (every run when it is the box's default, whose server every run uses whatever status.json says), or an open session
// of it. ext remove asks it before its plan, and every apply that drops the harness asks it again, so config sync and
// the web's configuration refuse as ext remove does. then is the caller's next step once nothing holds it ("remove ID"
// for ext remove, "sync again" for an apply).
func HarnessHeld(ctx context.Context, run sys.Runner, p box.Paths, id string, isDefault bool, then string) string {
	on := id
	if isDefault {
		on = ""
	}
	if apply.RunsHeldOnHarness(ctx, run, p, on) > 0 {
		return fmt.Sprintf("A run on %s has not ended. Wait for it, or run sudo abox stop TASK, then %s", id, then)
	}
	if session.Attached(ctx, run, id) {
		return fmt.Sprintf("A session of %s is open. Close it, then %s", id, then)
	}
	return ""
}
