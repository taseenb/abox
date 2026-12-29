package engine

import (
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// dropPrevTrees deletes the previous tree an update kept (ext.PrevTree) of each extension whose record is settled:
// installed and not failed, or gone. `ext update ID --back` goes back until then; the update's own apply drops only
// the tree kept before it (the update keeps the new one once its apply ran).
func (e *Extensions) dropPrevTrees(state ext.State) {
	catalog := box.OutsideCatalog(e.P)
	if catalog == "" {
		return
	}
	dir := filepath.Join(catalog, ext.StagedDir, ext.PrevDir)
	entries, err := e.S.FS.ReadDir(dir)
	if err != nil {
		return
	}
	for _, d := range entries {
		id := strings.TrimSuffix(d.Name(), ".kept")
		if inst, ok := state[id]; ok && inst.Status == ext.StatusFailed {
			continue
		}
		if err := e.S.FS.RemoveAll(filepath.Join(dir, d.Name())); err != nil {
			e.B.Warn("could not delete the previous tree of %s: %v", id, err)
		}
	}
}
