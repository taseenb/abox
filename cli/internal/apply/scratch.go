package apply

import (
	"bytes"
	"fmt"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The scratch cleanup: box.ScratchServiceUnit in the person's account, started daily by
// box.ScratchTimerUnit. Installed with the account, on every install and upgrade; removed with it.

// ConvergeScratch writes the cleanup's units with the person's account and turns the timer on. It runs after the
// person's account exists. A test root without the person's home gets a warning and no unit.
func (b *Box) ConvergeScratch() error {
	dev := b.devNow()
	if b.Owners && dev.UID == "" {
		return fmt.Errorf("the person's account %s has no uid, so abox cannot install the scratch cleanup. Run sudo abox upgrade to make the account", dev.User)
	}
	if !b.isDir(dev.Home) {
		if !b.Owners {
			// a test root without the person's home (a suite that runs this step without the accounts step)
			b.Warn("the person's home %s does not exist, so abox did not install the scratch cleanup. Run sudo abox upgrade", dev.Home)
			return nil
		}
		return fmt.Errorf("the person's home %s does not exist, so abox cannot install the scratch cleanup. Run sudo abox upgrade to make the account", dev.Home)
	}
	changed := false
	for _, name := range []string{box.ScratchServiceUnit, box.ScratchTimerUnit} {
		text, err := b.RenderUnit(UnitTemplate(b.Src, name))
		if err != nil {
			return err
		}
		path := filepath.Join(b.P.Systemd, name)
		if old, err := b.S.FS.ReadFile(path); err != nil || !bytes.Equal(old, text) {
			if err := b.WriteRoot(path, text, 0o644); err != nil {
				return err
			}
			changed = true
		}
	}
	if err := b.Record(func(in *box.Instance) error {
		in.AddUnit(box.ScratchServiceUnit)
		in.AddUnit(box.ScratchTimerUnit)
		return nil
	}); err != nil {
		return err
	}
	if !changed && sys.Systemctl(b.ctx(), b.S.Runner, "is-active", "--quiet", box.ScratchTimerUnit) == nil {
		return nil
	}
	if err := b.ReloadSystemd(); err != nil {
		return err
	}
	if b.Enable(box.ScratchTimerUnit, true) != nil {
		b.Warn("could not start %s. Run sudo abox doctor", box.ScratchTimerUnit)
	}
	return nil
}
