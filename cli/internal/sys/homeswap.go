package sys

import (
	"errors"
	"io/fs"
	"path/filepath"
)

// SwapIn puts the folder stage, staged beside dest, in dest's place and removes what dest held. Where the kernel
// exchanges two names at once (Linux's renameat2), a reader of dest finds the old files or the new ones, never none;
// elsewhere dest is renamed to old, stage to dest, then old removed, an instant without dest (F2's note). A
// failed rename puts the old folder back.
func (h *Home) SwapIn(stage, dest, old string) error {
	if _, err := h.Lstat(dest); errors.Is(err, fs.ErrNotExist) {
		return h.Rename(stage, dest)
	} else if err != nil {
		return err
	}
	switch err := h.exchange(stage, dest); {
	case err == nil:
		return h.RemoveAll(stage)
	case !errors.Is(err, errors.ErrUnsupported):
		return err
	}
	if err := h.Rename(dest, old); err != nil {
		return err
	}
	if err := h.Rename(stage, dest); err != nil {
		_ = h.Rename(old, dest)
		return err
	}
	return h.RemoveAll(old)
}

// sameParent: a's and b's paths relative to the home, when both are in one folder.
func (h *Home) sameParent(a, b string) (dir, na, nb string, ok bool) {
	ra, err := h.rel(a)
	if err != nil {
		return "", "", "", false
	}
	rb, err := h.rel(b)
	if err != nil || filepath.Dir(ra) != filepath.Dir(rb) {
		return "", "", "", false
	}
	return filepath.Dir(ra), filepath.Base(ra), filepath.Base(rb), true
}
