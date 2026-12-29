package life

import (
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/box"
)

// stateKept: the state an uninstall keeps in retained.json (removed by --purge-data and purge-retained).
func stateKept(p box.Paths) []string {
	return []string{filepath.Dir(box.SkillsStore(p)), box.ConfigSyncState(p)}
}
