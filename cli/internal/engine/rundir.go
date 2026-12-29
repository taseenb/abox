package engine

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// RemoveRunDir removes /run/ID (and /run/private/ID, DynamicUser='s). A release harness's /run/ID is emptied instead
// while the box stays (not in an uninstall): every other harness's running units hide it (InaccessiblePaths=), and
// removing it would lift that wall in them, so the folder its next add makes would be theirs to read until they restart.
func (b *undoBox) RemoveRunDir(path string) error {
	id := strings.TrimPrefix(path, "/run/")
	if !box.IsHarness(id) || b.e.Uninstalling {
		if err := b.RemoveBoxPath(path); err != nil {
			return err
		}
		return b.RemoveBoxPath("/run/private/" + id)
	}
	dir := b.e.P.Root + path
	entries, err := b.e.S.FS.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, en := range entries {
		if err := b.e.S.FS.RemoveAll(filepath.Join(dir, en.Name())); err != nil {
			return err
		}
	}
	return nil
}
