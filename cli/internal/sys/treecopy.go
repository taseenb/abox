package sys

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"time"
)

// CopyTree is `cp -a SRC DST` for root's own trees: DST must not exist; mode, owner, group and mtime kept; a link
// copied as a link, never followed; a FIFO, socket, device or a hard link's second name is an error; files open
// O_NOFOLLOW, checked to be the regular file listed.
func CopyTree(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s already exists", dst)
	}
	return copyEntryTree(src, dst)
}

func CopyTreeBut(src, dst string, skip ...string) error {
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s already exists", dst)
	}
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory: it is not copied", src)
	}
	if err := os.Mkdir(dst, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if slices.Contains(skip, e.Name()) {
			continue
		}
		if err := copyEntryTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			return err
		}
	}
	return finish(dst, info)
}

func copyEntryTree(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	mode := info.Mode()
	switch {
	case mode&fs.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if err := os.Symlink(target, dst); err != nil {
			return err
		}
		return keepOwner(dst, info)
	case mode.IsDir():
		if err := os.Mkdir(dst, 0o700); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyEntryTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return finish(dst, info)
	case mode.IsRegular():
		if err := copyRegular(src, dst, info); err != nil {
			return err
		}
		return finish(dst, info)
	default:
		return fmt.Errorf("%s is not a file, a directory or a link (%v): it is not copied", src, mode.Type())
	}
}

func copyRegular(src, dst string, listed fs.FileInfo) (err error) {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	got, err := in.Stat()
	if err != nil {
		return err
	}
	if !got.Mode().IsRegular() || !os.SameFile(got, listed) {
		return fmt.Errorf("%s changed while it was copied", src)
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	_, err = io.Copy(out, in)
	return err
}

// the mode is set after the owner: chown clears the set-id bits
func finish(dst string, info fs.FileInfo) error {
	if err := keepOwner(dst, info); err != nil {
		return err
	}
	if err := os.Chmod(dst, info.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)); err != nil {
		return err
	}
	return os.Chtimes(dst, time.Time{}, info.ModTime())
}

func keepOwner(dst string, info fs.FileInfo) error {
	uid, gid, ok := FileOwner(info)
	if !ok {
		return nil
	}
	err := os.Lchown(dst, uid, gid)
	if err != nil && errors.Is(err, syscall.EPERM) && os.Geteuid() != 0 {
		return nil
	}
	return err
}

// SwapDir renames DEST (never following a link) aside to OLD and STAGE into place; OLD is put back on failure.
func SwapDir(stage, dest, old string) (moved bool, err error) {
	if _, err := os.Lstat(dest); err == nil {
		if err := os.Rename(dest, old); err != nil {
			return false, err
		}
		moved = true
	}
	if err := os.Rename(stage, dest); err != nil {
		if moved {
			_ = os.Rename(old, dest)
		}
		return false, err
	}
	return moved, nil
}

func MkdirNew(path string, mode fs.FileMode) error {
	if err := os.Mkdir(path, mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

func MkdirP(path string) error { return os.MkdirAll(path, 0o777) }

func SetModTime(path string, mod time.Time) error { return os.Chtimes(path, time.Time{}, mod) }

// RestoreDir stages a copy of SRC beside DEST (a failed copy cannot destroy the working tree), then swaps it in.
func RestoreDir(src, dest string) bool {
	var r [3]byte
	_, _ = rand.Read(r[:])
	suffix := strconv.FormatInt(time.Now().Unix(), 10) + "." + strconv.Itoa(os.Getpid()) + "." + hex.EncodeToString(r[:])
	stage, old := dest+".restore."+suffix, dest+".rollback."+suffix
	if err := CopyTree(src, stage); err != nil {
		_ = os.RemoveAll(stage)
		return false
	}
	moved, err := SwapDir(stage, dest, old)
	if err != nil {
		_ = os.RemoveAll(stage)
		return false
	}
	if moved {
		_ = os.RemoveAll(old)
	}
	return true
}

func CopyInto(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		from, to := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())
		if e.IsDir() {
			if info, err := os.Lstat(to); err == nil && info.IsDir() {
				if err := CopyInto(from, to); err != nil {
					return err
				}
				continue
			}
		}
		if _, err := os.Lstat(to); err == nil {
			if err := os.RemoveAll(to); err != nil {
				return err
			}
		}
		if err := CopyTree(from, to); err != nil {
			return err
		}
	}
	return nil
}
