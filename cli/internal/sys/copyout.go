//go:build unix

package sys

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"syscall"
)

// CopyOut copies the tree at path into dest, for root, from a home whose owner is not trusted:
//
//   - dest must not exist: made 0700 in an existing, non-link parent that is not the untrusted owner's and no one
//     else can write unless sticky, so nothing can be planted in or swapped for dest;
//   - every entry is read through the home's os.Root (no link followed), written through dest's, files O_EXCL;
//   - only directories, regular files and links (as links) are copied, permission bits only (no setuid, setgid or
//     sticky); anything else is skipped and named;
//   - every entry is Lchown'd to uid:gid; -1 keeps the writer's.
func (h *Home) CopyOut(src, dest string, untrusted, uid, gid int) (skipped []string, err error) {
	rel, err := h.rel(src)
	if err != nil {
		return nil, err
	}
	if info, err := h.root.Lstat(rel); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory in the home", src)
	}
	if err := checkCopyParent(filepath.Dir(dest), untrusted); err != nil {
		return nil, err
	}
	if err := os.Mkdir(dest, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("%s exists. Give a directory that does not exist yet", dest)
		}
		return nil, err
	}
	out, err := os.OpenRoot(dest)
	if err != nil {
		return nil, err
	}
	defer func() { _ = out.Close() }()
	if err := out.Lchown(".", uid, gid); err != nil {
		return nil, err
	}
	err = fs.WalkDir(h.root.FS(), rel, func(name string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if name == rel {
			return nil
		}
		to, _ := filepath.Rel(rel, name)
		info, err := h.root.Lstat(name)
		if err != nil {
			return err
		}
		perm := info.Mode().Perm()
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := h.root.Readlink(name)
			if err != nil {
				return err
			}
			if err := out.Symlink(target, to); err != nil {
				return err
			}
			return out.Lchown(to, uid, gid)
		case info.IsDir():
			if err := out.Mkdir(to, perm); err != nil {
				return err
			}
			if err := out.Chmod(to, perm); err != nil {
				return err
			}
		case info.Mode().IsRegular():
			if err := copyEntry(h.root, out, name, to, perm); err != nil {
				return err
			}
		default:
			skipped = append(skipped, path.Join(src, to))
			return nil
		}
		if err := out.Lchown(to, uid, gid); err != nil {
			return err
		}
		return out.Chtimes(to, info.ModTime(), info.ModTime())
	})
	return skipped, err
}

func copyEntry(in, out *os.Root, name, to string, perm fs.FileMode) error {
	r, err := in.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	if info, err := r.Stat(); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%s changed while it was copied", name)
	}
	w, err := out.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return out.Chmod(to, perm)
}

func checkCopyParent(parent string, untrusted int) error {
	info, err := os.Lstat(parent)
	if err != nil {
		return fmt.Errorf("the destination's directory %s: %w", parent, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("the destination's directory %s is not a directory. A link is not accepted", parent)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot tell who owns %s", parent)
	}
	if untrusted >= 0 && int(st.Uid) == untrusted {
		return fmt.Errorf("the destination's directory %s belongs to the service account", parent)
	}
	if info.Mode().Perm()&0o022 != 0 && info.Mode()&fs.ModeSticky == 0 {
		return fmt.Errorf("the destination's directory %s can be written by others", parent)
	}
	return nil
}
