package sys

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/taseenb/abox/cli/internal/secret"
)

// FS is the filesystem as the CLI sees it; paths are complete (box.Paths has put ABOX_ROOT in front).
type FS interface {
	ReadFile(path string) ([]byte, error)
	ReadFileLimit(path string, limit int64) ([]byte, error)
	Open(path string) (io.ReadSeekCloser, error)
	Stat(path string) (fs.FileInfo, error)
	Lstat(path string) (fs.FileInfo, error)
	ReadDir(path string) ([]fs.DirEntry, error)
	// WriteFile replaces the file atomically: a reader sees the old file or the new one, never half of one.
	WriteFile(path string, data []byte, mode fs.FileMode) error
	// CreateFile writes in place (created or emptied, never through a link, exactly mode), no temp file or sync: for
	// private trees nothing reads before they are complete.
	CreateFile(path string, data []byte, mode fs.FileMode) error
	// WriteSecret is WriteFile for a credential: no group or other bits, never more open, even while written.
	WriteSecret(path string, s secret.Secret, mode fs.FileMode) error
	EnsureDir(path string, mode fs.FileMode) error
	// OwnDir is EnsureDir with an owner and group (-1 keeps one), set on the folder itself: a link at path is refused, also
	// one that takes the folder's place meanwhile.
	OwnDir(path string, mode fs.FileMode, uid, gid int) error
	Remove(path string) error
	RemoveAll(path string) error
	Rename(oldPath, newPath string) error
	Chmod(path string, mode fs.FileMode) error
	MkdirTemp(dir, pattern string) (string, error)
	CreateTemp(dir, pattern string) (string, error)
	Readlink(path string) (string, error)
	// ReadTree reads the tree below dir in name order with every regular file's content, never leaving dir; an entry
	// replaced while read ends with ErrTreeChanged. Links, devices and pipes are never opened.
	ReadTree(dir string, limits TreeLimits) ([]TreeEntry, error)
	// WriteFileAs is WriteFile with an owner and group (-1 keeps one) given before the file takes its name.
	WriteFileAs(path string, data []byte, mode fs.FileMode, uid, gid int) error
	Lchown(path string, uid, gid int) error
	Link(oldPath, newPath string) error
	Symlink(oldName, newPath string) error
	CreateWriter(path string, mode fs.FileMode) (io.WriteCloser, error)
	// AppendFile adds data in one O_APPEND write, never through a link (each shared log line whole); created: made it.
	AppendFile(path string, data []byte, mode fs.FileMode) (created bool, err error)
	// Walk is filepath.WalkDir: root first, then each entry in name order; a link is reported, never followed.
	Walk(root string, fn fs.WalkDirFunc) error
	// Resolve is filepath.EvalSymlinks: the path with every link in it followed.
	Resolve(path string) (string, error)
}

var ErrTooLarge = errors.New("larger than its limit")

// NoSync leaves out each atomic write's sync, for a throwaway world. A box always syncs.
type OSFS struct{ NoSync bool }

var syncFile = (*os.File).Sync

func unsafePath(path string) error {
	if path == "" || path == "/" || filepath.Clean(path) == "/" {
		return fmt.Errorf("refusing to manage unsafe path: %q", path)
	}
	return nil
}

func (OSFS) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }

func (OSFS) Open(path string) (io.ReadSeekCloser, error) { return os.Open(path) }

func (OSFS) ReadFileLimit(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	// one buffer filled in place: a growing one would leave copies a caller wiping a secret could not reach
	buf := make([]byte, limit+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		clear(buf)
		return nil, err
	}
	if int64(n) > limit {
		clear(buf)
		return nil, ErrTooLarge
	}
	return buf[:n:n], nil
}
func (OSFS) Stat(path string) (fs.FileInfo, error)      { return os.Stat(path) }
func (OSFS) Lstat(path string) (fs.FileInfo, error)     { return os.Lstat(path) }
func (OSFS) ReadDir(path string) ([]fs.DirEntry, error) { return os.ReadDir(path) }
func (OSFS) Remove(path string) error                   { return os.Remove(path) }
func (OSFS) Rename(oldPath, newPath string) error       { return os.Rename(oldPath, newPath) }
func (OSFS) Chmod(path string, mode fs.FileMode) error  { return os.Chmod(path, mode) }

func (OSFS) Lchown(path string, uid, gid int) error { return os.Lchown(path, uid, gid) }

func (OSFS) Link(oldPath, newPath string) error { return os.Link(oldPath, newPath) }

func (OSFS) Readlink(path string) (string, error) { return os.Readlink(path) }

func (OSFS) Walk(root string, fn fs.WalkDirFunc) error { return filepath.WalkDir(root, fn) }

func (OSFS) Resolve(path string) (string, error) { return filepath.EvalSymlinks(path) }

func (OSFS) MkdirTemp(dir, pattern string) (string, error) { return os.MkdirTemp(dir, pattern) }

func (OSFS) CreateTemp(dir, pattern string) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func (OSFS) RemoveAll(path string) error {
	if err := unsafePath(path); err != nil {
		return err
	}
	return os.RemoveAll(path)
}

func (OSFS) EnsureDir(path string, mode fs.FileMode) error {
	if err := unsafePath(path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	if err := os.Mkdir(path, mode); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
		if info, serr := os.Stat(path); serr != nil || !info.IsDir() {
			return &fs.PathError{Op: "mkdir", Path: path, Err: syscall.ENOTDIR}
		}
	}
	return os.Chmod(path, mode)
}

func (OSFS) OwnDir(path string, mode fs.FileMode, uid, gid int) error {
	if err := unsafePath(path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	if err := os.Mkdir(path, mode); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	dir, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	if err := dir.Chmod(mode); err != nil {
		return err
	}
	return dir.Chown(uid, gid)
}

func (o OSFS) WriteFile(path string, data []byte, mode fs.FileMode) error {
	return writeAtomic(path, data, mode, -1, -1, !o.NoSync)
}

// The file is opened 0600 and given its mode on the descriptor, so a umask does not change it.
func (OSFS) CreateFile(path string, data []byte, mode fs.FileMode) (err error) {
	if err := unsafePath(path); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Chmod(mode)
}

func (OSFS) Symlink(oldName, newPath string) error {
	return os.Symlink(oldName, newPath)
}

func (OSFS) CreateWriter(path string, mode fs.FileMode) (io.WriteCloser, error) {
	if err := unsafePath(path); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func (OSFS) AppendFile(path string, data []byte, mode fs.FileMode) (created bool, err error) {
	if err := unsafePath(path); err != nil {
		return false, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err == nil {
		created = true
		if err := f.Chmod(mode); err != nil {
			_ = f.Close()
			return true, err
		}
	} else if errors.Is(err, fs.ErrExist) {
		if f, err = os.OpenFile(path, os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0); err != nil {
			return false, err
		}
	} else {
		return false, err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	_, err = f.Write(data)
	return created, err
}

func (o OSFS) WriteFileAs(path string, data []byte, mode fs.FileMode, uid, gid int) error {
	return writeAtomic(path, data, mode, uid, gid, !o.NoSync)
}

func (o OSFS) WriteSecret(path string, s secret.Secret, mode fs.FileMode) error {
	if mode&0o077 != 0 {
		return fmt.Errorf("a secret cannot be written with mode %04o: it must not be open to the group or others", mode.Perm())
	}
	return writeAtomic(path, s.Reveal(), mode, -1, -1, !o.NoSync)
}

// writeAtomic: os.CreateTemp makes the file 0600, so nothing is readable by others before the mode is set.
func writeAtomic(path string, data []byte, mode fs.FileMode, uid, gid int, sync bool) (err error) {
	if err := unsafePath(path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if sync {
		if err = syncFile(tmp); err != nil {
			return err
		}
	}
	if err = tmp.Chmod(mode); err != nil {
		return err
	}
	if uid >= 0 || gid >= 0 {
		if err = tmp.Chown(uid, gid); err != nil {
			return err
		}
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
