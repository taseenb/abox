package diag

import (
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/box"
)

// extSliceMissing: the extensions' slice (box.ExtSliceUnit) when its file is not there, for checkUnits' unit files. It
// is a static unit (no [Install]; active while one of their services runs), so its file alone is checked: a slice with
// no file still starts, with the default weights, and the extensions no longer yield to the core. doctor --fix installs
// it (InstallServiceUnits).
func (d *Doctor) extSliceMissing() []string {
	if isRegular(d.s.FS, filepath.Join(d.p.Systemd, box.ExtSliceUnit)) {
		return nil
	}
	return []string{box.ExtSliceUnit}
}
