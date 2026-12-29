package sys

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
)

// MakeMissingDir makes the folders of path that are missing, each the account's (UID, GID) with mode, and leaves the
// ones there as they are. It stops, with no error, at a link or a file, and below a folder the account does not own
// (with an owner set: the account could not make a folder there itself).
func (h *Home) MakeMissingDir(path string, mode fs.FileMode) error {
	rel, err := h.rel(path)
	if err != nil {
		return err
	}
	cur := "."
	for _, name := range strings.Split(filepath.ToSlash(rel), "/") {
		parent := cur
		cur = filepath.Join(cur, name)
		info, err := h.root.Lstat(cur)
		switch {
		case err == nil && info.IsDir():
			continue
		case err == nil, !errors.Is(err, fs.ErrNotExist):
			return nil
		}
		if h.UID >= 0 {
			if p, err := h.root.Lstat(parent); err != nil || !h.owns(p) {
				return nil
			}
		}
		if err := h.root.Mkdir(cur, mode); err != nil {
			return err
		}
		if h.UID >= 0 || h.GID >= 0 {
			if err := h.root.Lchown(cur, h.UID, h.GID); err != nil {
				return err
			}
		}
		if err := h.root.Chmod(cur, mode); err != nil {
			return err
		}
	}
	return nil
}

// owns: the account owns the file.
func (h *Home) owns(info fs.FileInfo) bool {
	uid, _, ok := FileOwner(info)
	return ok && uid == h.UID
}
