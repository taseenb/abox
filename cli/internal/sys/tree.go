package sys

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"syscall"
	"time"
)

type TreeEntry struct {
	Name    string
	Mode    fs.FileMode
	ModTime time.Time
	Size    int64
	Link    string
	Data    []byte
}

type TreeLimits struct {
	Entries int
	Bytes   int64
	// Skip leaves out this name and all it holds unopened and uncounted (a .git costs nothing); more than
	// skippedPerEntry skips per entry end the read with ErrTreeLimit.
	Skip func(name string) bool
}

const skippedPerEntry = 16

var (
	ErrTreeLimit   = errors.New("the tree is larger than its limits")
	ErrTreeChanged = errors.New("the tree changed while it was read")
)

var (
	testHookBeforeOpen func(name string)
	testHookListed     func(name string, names int)
)

// ReadTree resolves every name below one os.Root of dir and checks each opened entry is what its Lstat described.
func (OSFS) ReadTree(dir string, limits TreeLimits) ([]TreeEntry, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	r := treeReader{root: root, limits: limits, seen: map[[2]uint64]string{}}
	top, err := root.Lstat(".")
	if err != nil {
		return nil, err
	}
	err = r.readDir(".", top)
	return r.entries, err
}

type treeReader struct {
	root    *os.Root
	limits  TreeLimits
	entries []TreeEntry
	bytes   int64
	skipped int
	seen    map[[2]uint64]string // device and inode of a regular file already read: a further name is a hard link
}

func (r *treeReader) readDir(name string, looked fs.FileInfo) error {
	f, err := r.open(name, looked)
	if err != nil {
		return err
	}
	names, listed, err := r.list(f, name)
	_ = f.Close()
	if testHookListed != nil {
		testHookListed(name, listed)
	}
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, n := range names {
		if err := r.entry(path.Join(name, n)); err != nil {
			return err
		}
	}
	return nil
}

// list is the names Skip keeps: at most the limit's room plus one, so a million-name directory costs only the limit.
func (r *treeReader) list(f *os.File, name string) (kept []string, listed int, err error) {
	room := r.limits.Entries - len(r.entries) + 1
	for len(kept) < room {
		names, err := f.Readdirnames(room - len(kept))
		listed += len(names)
		for _, n := range names {
			if r.limits.Skip != nil && r.limits.Skip(path.Join(name, n)) {
				r.skipped++
				continue
			}
			kept = append(kept, n)
		}
		switch {
		case err == io.EOF, err == nil && len(names) == 0:
			return kept, listed, nil
		case err != nil:
			return nil, listed, err
		case r.skipped > skippedPerEntry*r.limits.Entries:
			return nil, listed, ErrTreeLimit
		}
	}
	return kept, listed, nil
}

func (r *treeReader) entry(name string) error {
	fi, err := r.root.Lstat(name)
	if err != nil {
		return err
	}
	e := TreeEntry{Name: name, Mode: fi.Mode(), ModTime: fi.ModTime()}
	switch {
	case fi.IsDir():
		if err := r.add(e); err != nil {
			return err
		}
		return r.readDir(name, fi)
	case fi.Mode()&fs.ModeSymlink != 0:
		if e.Link, err = r.root.Readlink(name); err != nil {
			return err
		}
	case fi.Mode().IsRegular():
		if err := r.readFile(&e, fi); err != nil {
			return err
		}
	}
	return r.add(e)
}

func (r *treeReader) add(e TreeEntry) error {
	r.entries = append(r.entries, e)
	if len(r.entries) > r.limits.Entries || r.bytes > r.limits.Bytes {
		return ErrTreeLimit
	}
	return nil
}

func (r *treeReader) readFile(e *TreeEntry, looked fs.FileInfo) error {
	f, err := r.open(e.Name, looked)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	e.Size = opened.Size()
	if dev, ino, links, ok := FileID(opened); ok && links > 1 {
		key := [2]uint64{dev, ino}
		if first, ok := r.seen[key]; ok {
			e.Link = first
			return nil
		}
		r.seen[key] = e.Name
	}
	if r.bytes += e.Size; r.bytes > r.limits.Bytes {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, e.Size+1))
	if err != nil {
		return err
	}
	if int64(len(data)) != e.Size {
		return fmt.Errorf("%w: %s", ErrTreeChanged, e.Name)
	}
	e.Data = data
	return nil
}

// open checks what opened is what Lstat described; O_NONBLOCK so a swapped-in pipe cannot hold the reader.
func (r *treeReader) open(name string, looked fs.FileInfo) (*os.File, error) {
	if testHookBeforeOpen != nil && name != "." {
		testHookBeforeOpen(name)
	}
	f, err := r.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !os.SameFile(looked, opened) || looked.Mode().Type() != opened.Mode().Type() {
		_ = f.Close()
		return nil, fmt.Errorf("%w: %s", ErrTreeChanged, name)
	}
	return f, nil
}
