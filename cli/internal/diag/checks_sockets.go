package diag

import (
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/box"
)

// agentdSocketsMissing: agentd's own sockets (run-state@1's, the control API's). Its unit wants them and nothing
// enables them, so only their unit files are checked (the doctor's "unit files" row).
func (d *Doctor) agentdSocketsMissing() []string {
	var missing []string
	for _, unit := range []string{"abox-agentd.socket", box.ControlSocketUnit} {
		if !isRegular(d.s.FS, filepath.Join(d.p.Systemd, unit)) {
			missing = append(missing, unit)
		}
	}
	return missing
}
