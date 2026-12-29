package engine

import (
	"errors"
	"fmt"
	"slices"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// change makes one planned change: an install or update converges the extension, a removal removes it.
func (e *Extensions) change(c ext.Change, desired ext.Desired) error {
	switch c.Action {
	case ext.ActionInstall, ext.ActionUpdate:
		if c.Why != "" {
			// the plan's reason, in the log as on the terminal
			e.B.Info("extension %s %s: %s (%s)", c.ID, c.Version, c.Action, c.Why)
		} else {
			e.B.Info("extension %s %s: %s", c.ID, c.Version, c.Action)
		}
		err := e.checkEntry(e.Cat[c.ID])
		if err == nil {
			err = e.markConverging(c.ID)
		}
		if err == nil {
			err = e.converge(c.ID, desired[c.ID], others(desired, c.ID))
		}
		return err
	case ext.ActionRemove:
		e.B.Info("extension %s: remove", c.ID)
		state, err := e.State()
		if err == nil {
			err = e.remove(c.ID, false, ext.KeptPackages(e.Cat, state, sortedKeys(desired)))
		}
		return err
	}
	return nil
}

// blocked refuses a change that depends on an extension that failed earlier in this apply: an install or update that
// requires it, or the removal of an extension it requires (its own removal failed, so it still needs it).
func (e *Extensions) blocked(c ext.Change, failures []apply.ExtensionFailure) error {
	for _, f := range failures {
		if c.Action == ext.ActionRemove {
			if m := e.Cat[f.ID]; m != nil && slices.Contains(m.Requires, c.ID) {
				return fmt.Errorf("extension %s requires it, and its change failed", f.ID)
			}
			continue
		}
		if m := e.Cat[c.ID]; m != nil && slices.Contains(m.Requires, f.ID) {
			return fmt.Errorf("it requires %s, which failed", f.ID)
		}
	}
	return nil
}

// fatal: a failure that stops the apply before the core settles. The core's units are ordered around the active
// harness; an upgrade's rollback wants the first failure; after a signal nothing new starts.
func (e *Extensions) fatal(id string, err error) bool {
	if errors.Is(err, sys.ErrInterrupted) {
		return true
	}
	if e.cfg != nil && e.cfg.Harness == id {
		return true
	}
	return e.S.Getenv != nil && e.S.Getenv(UpgradeSnapshotEnv) != ""
}
