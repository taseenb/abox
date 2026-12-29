package sys

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Home is a directory another account owns, which root writes into without ever following a link out of it (the
// account can plant ~/.hindsight -> /etc): every path goes through an os.Root of the home.
type Home struct {
	Dir      string
	UID, GID int
	root     *os.Root
}

func OpenHome(dir string, uid, gid int) (*Home, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("cannot open %s: %w", dir, err)
	}
	return &Home{Dir: dir, UID: uid, GID: gid, root: root}, nil
}

func (h *Home) Close() error { return h.root.Close() }

func (h *Home) rel(path string) (string, error) {
	r, err := filepath.Rel(h.Dir, path)
	if err != nil || r == ".." || strings.HasPrefix(r, "../") || filepath.IsAbs(r) {
		return "", fmt.Errorf("%s is not under %s", path, h.Dir)
	}
	return r, nil
}

func (h *Home) notALink(path, rel string) error {
	if info, err := h.root.Lstat(rel); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("refusing to manage a symbolic link: %s (remove it, then re-run)", path)
	}
	return nil
}

func (h *Home) EnsureDir(path string, mode fs.FileMode) error {
	rel, err := h.rel(path)
	if err != nil {
		return err
	}
	if err := h.notALink(path, rel); err != nil {
		return err
	}
	if err := h.root.MkdirAll(rel, mode); err != nil {
		return err
	}
	if err := h.notALink(path, rel); err != nil {
		return err
	}
	if h.UID >= 0 || h.GID >= 0 {
		if err := h.root.Lchown(rel, h.UID, h.GID); err != nil {
			return err
		}
	}
	return h.root.Chmod(rel, mode)
}

// WriteFile replaces the file atomically; a link at the path is replaced, never followed.
func (h *Home) WriteFile(path string, data []byte, mode fs.FileMode) (err error) {
	rel, err := h.rel(path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(rel)
	if info, serr := h.root.Lstat(dir); serr != nil || !info.IsDir() {
		return fmt.Errorf("the parent directory of %s is missing. Apply the manifest first", path)
	}
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+filepath.Base(rel)+".tmp-"+hex.EncodeToString(suffix[:]))
	f, err := h.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = h.root.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if h.UID >= 0 || h.GID >= 0 {
		if err = f.Chown(h.UID, h.GID); err != nil {
			return err
		}
	}
	if err = f.Close(); err != nil {
		return err
	}
	return h.root.Rename(tmp, rel)
}

func (h *Home) Chmod(path string, mode fs.FileMode) error {
	rel, err := h.rel(path)
	if err != nil {
		return err
	}
	if err := h.notALink(path, rel); err != nil {
		return err
	}
	return h.root.Chmod(rel, mode)
}

func (h *Home) Chtimes(path string, mod time.Time) error {
	rel, err := h.rel(path)
	if err != nil {
		return err
	}
	if err := h.notALink(path, rel); err != nil {
		return err
	}
	return h.root.Chtimes(rel, time.Time{}, mod)
}

func (h *Home) ReadFile(path string) ([]byte, error) {
	rel, err := h.rel(path)
	if err != nil {
		return nil, err
	}
	return h.root.ReadFile(rel)
}

// ReadRegularLimit: no link followed; a pipe or device is refused without blocking; ErrTooLarge past limit bytes.
func (h *Home) ReadRegularLimit(path string, limit int64) ([]byte, error) {
	data, _, err := h.ReadRegular(path, limit)
	return data, err
}

func (h *Home) ReadRegular(path string, limit int64) ([]byte, fs.FileInfo, error) {
	f, info, err := h.openRegular(path)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > limit {
		return nil, nil, ErrTooLarge
	}
	return data, info, nil
}

func (h *Home) openRegular(path string) (*os.File, fs.FileInfo, error) {
	rel, err := h.rel(path)
	if err != nil {
		return nil, nil, err
	}
	// os.Root follows an in-root link even with O_NOFOLLOW: check the last name first
	named, err := h.root.Lstat(rel)
	if err != nil {
		return nil, nil, err
	}
	if named.Mode()&fs.ModeSymlink != 0 {
		return nil, nil, fmt.Errorf("%s is a symbolic link, and abox does not follow it", path)
	}
	f, err := h.root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !os.SameFile(named, info) {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%s changed while it was opened", path)
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%s is not a regular file", path)
	}
	return f, info, nil
}

// CopyFileOut copies the regular file at path (no link followed) to dest, a new file of root's at 0600.
func (h *Home) CopyFileOut(path, dest string) (err error) {
	f, _, err := h.openRegular(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	_, err = io.Copy(out, f)
	return err
}

// CopyIn copies root's regular file or folder src into the home at dest, which must not exist; folders >= 0700.
func (h *Home) CopyIn(src, dest string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dest, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return h.EnsureDir(to, info.Mode().Perm()|0o700)
		case d.Type().IsRegular():
			return h.copyFileIn(p, to, info.Mode().Perm())
		}
		return fmt.Errorf("%s is not a regular file or a folder", p)
	})
}

func (h *Home) copyFileIn(src, dest string, mode fs.FileMode) (err error) {
	rel, err := h.rel(dest)
	if err != nil {
		return err
	}
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := h.root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = h.root.Remove(rel)
		}
	}()
	if _, err = io.Copy(out, in); err != nil {
		return err
	}
	if h.UID >= 0 || h.GID >= 0 {
		if err = out.Chown(h.UID, h.GID); err != nil {
			return err
		}
	}
	return out.Chmod(mode)
}

// Rename moves from to to, both in the home; a link is moved as a link, never followed.
func (h *Home) Rename(from, to string) error {
	a, err := h.rel(from)
	if err != nil {
		return err
	}
	b, err := h.rel(to)
	if err != nil {
		return err
	}
	return h.root.Rename(a, b)
}

// ReadRegularTail reads a growing log from its end, block bytes at a time, until enough says it suffices.
func (h *Home) ReadRegularTail(path string, block, limit int64, enough func(block []byte) bool) ([]byte, error) {
	f, info, err := h.openRegular(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var blocks [][]byte
	pos, total := info.Size(), int64(0)
	for pos > 0 {
		n := min(block, pos)
		if total+n > limit {
			return nil, ErrTooLarge
		}
		b := make([]byte, n)
		if _, err := f.ReadAt(b, pos-n); err != nil {
			return nil, err
		}
		pos, total = pos-n, total+n
		blocks = append(blocks, b)
		if enough(b) {
			break
		}
	}
	out := make([]byte, 0, total)
	for i := len(blocks) - 1; i >= 0; i-- {
		out = append(out, blocks[i]...)
	}
	// the read stopped mid-file: its first line is whole only when the byte before it ends a line
	var before [1]byte
	if pos > 0 {
		if _, err := f.ReadAt(before[:], pos-1); err != nil {
			return nil, err
		}
	}
	if pos > 0 && before[0] != '\n' {
		if i := bytes.IndexByte(out, '\n'); i >= 0 {
			out = out[i+1:]
		} else {
			out = out[:0]
		}
	}
	return out, nil
}

func (h *Home) Lstat(path string) (fs.FileInfo, error) {
	rel, err := h.rel(path)
	if err != nil {
		return nil, err
	}
	return h.root.Lstat(rel)
}

func (h *Home) Stat(path string) (fs.FileInfo, error) {
	rel, err := h.rel(path)
	if err != nil {
		return nil, err
	}
	return h.root.Stat(rel)
}

// a directory's own order is the file system's (sorted on macOS, hashed on ext4), so ReadDir lists in name order
func (h *Home) ReadDir(path string) ([]fs.DirEntry, error) {
	rel, err := h.rel(path)
	if err != nil {
		return nil, err
	}
	f, err := h.root.Open(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	entries, err := f.ReadDir(-1)
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, err
}

func (h *Home) Remove(path string) error {
	rel, err := h.rel(path)
	if err != nil {
		return err
	}
	if err := h.root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (h *Home) RemoveAll(path string) error {
	rel, err := h.rel(path)
	if err != nil {
		return err
	}
	if rel == "." {
		return fmt.Errorf("refusing to remove the home %s", path)
	}
	return h.root.RemoveAll(rel)
}

// DiskUsage is `du -sk PATH`: KiB on disk, hard links counted once, no link followed.
func (h *Home) DiskUsage(path string) (kib int64, ok bool) {
	rel, err := h.rel(path)
	if err != nil {
		return 0, false
	}
	seen := map[[2]uint64]bool{}
	var blocks int64
	var walk func(rel string) bool
	walk = func(rel string) bool {
		info, err := h.root.Lstat(rel)
		if err != nil {
			return false
		}
		if dev, ino, _, ok := FileID(info); ok {
			if seen[[2]uint64{dev, ino}] {
				return true
			}
			seen[[2]uint64{dev, ino}] = true
		}
		if n, ok := FileBlocks(info); ok {
			blocks += n
		}
		if !info.IsDir() {
			return true
		}
		f, err := h.root.Open(rel)
		if err != nil {
			return true
		}
		entries, _ := f.ReadDir(-1)
		_ = f.Close()
		for _, e := range entries {
			walk(filepath.Join(rel, e.Name()))
		}
		return true
	}
	if !walk(rel) {
		return 0, false
	}
	return (blocks*512 + 1023) / 1024, true
}

// Symlink makes path a link to target, owned as the Home's, replacing an entry; a linked parent is never followed.
func (h *Home) Symlink(target, path string) error {
	rel, err := h.rel(path)
	if err != nil {
		return err
	}
	if info, err := h.root.Lstat(rel); err == nil {
		if info.Mode()&fs.ModeSymlink != 0 {
			if now, err := h.root.Readlink(rel); err == nil && now == target {
				return h.chownLink(rel)
			}
		}
		if err := h.root.RemoveAll(rel); err != nil {
			return err
		}
	}
	if err := h.root.Symlink(target, rel); err != nil {
		return err
	}
	return h.chownLink(rel)
}

func (h *Home) chownLink(rel string) error {
	if h.UID >= 0 || h.GID >= 0 {
		return h.root.Lchown(rel, h.UID, h.GID)
	}
	return nil
}
