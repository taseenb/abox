package sys

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/box"
)

// InstanceFile is the instance manifest on disk: read strictly, each write atomic, 0644, root's when Owners. It holds
// the last document with the file's identity (os.SameFile, size, mtime), so an Edit rereads only when another writer
// changed it and writes nothing when unchanged. Not for concurrent use.
type InstanceFile struct {
	FS     FS
	Path   string
	Owners bool

	held *box.Instance // the document as the file holds it, while the file is the one id names
	data []byte        // its bytes
	id   fs.FileInfo   // the file's Lstat when held was read or written
}

// Read is the manifest, decoded strictly (box.LoadInstance): a missing file is fs.ErrNotExist.
func (f *InstanceFile) Read() (*box.Instance, error) {
	return box.LoadInstance(f.FS, f.Path)
}

// Init writes the manifest of an install by admin at UTC time at, keeping a valid one's records, install id and
// created_at. A file that is not a valid manifest is refused, never overwritten. The only writer that makes the folder.
func (f *InstanceFile) Init(admin, home, at string, newID func() (string, error)) error {
	in, err := f.Read()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		in = &box.Instance{}
	case err != nil:
		return err
	case !in.Valid():
		return fmt.Errorf("%s is not a valid %s file, so abox does not overwrite it. Move it aside and run the command again", f.Path, box.InstanceSchema)
	}
	id := in.InstallID
	if !box.ValidInstallID(id) {
		if id, err = newID(); err != nil {
			return fmt.Errorf("cannot make an install id: %w", err)
		}
	}
	in.Init(id, at, admin, home)
	if _, err := f.FS.Stat(filepath.Dir(f.Path)); err != nil {
		if err := f.FS.EnsureDir(filepath.Dir(f.Path), 0o755); err != nil {
			return fmt.Errorf("cannot make %s: %w", filepath.Dir(f.Path), err)
		}
	}
	return f.write(in)
}

// Edit changes the manifest: no file is no change; one that is not a valid abox/instance@1 is an error, never a
// silent no-op.
func (f *InstanceFile) Edit(change func(in *box.Instance) error) error {
	in, err := f.load()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("could not update %s: %w", f.Path, err)
	case !in.Valid():
		return fmt.Errorf("could not update %s: not a valid %s manifest", f.Path, box.InstanceSchema)
	}
	if err := change(in); err != nil {
		f.forget() // the change may have left the held document half changed
		return fmt.Errorf("could not update %s: %w", f.Path, err)
	}
	return f.write(in)
}

// load is the held document when the file is still the one it came from, else the file read and decoded again.
func (f *InstanceFile) load() (*box.Instance, error) {
	info, err := f.FS.Lstat(f.Path)
	if err == nil && f.held != nil && f.unchanged(info) {
		return f.held, nil
	}
	f.forget()
	if err != nil {
		return nil, err
	}
	data, err := f.FS.ReadFile(f.Path)
	if err != nil {
		return nil, err
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	}
	f.held, f.data, f.id = in, data, info
	return in, nil
}

// unchanged: the file at the path is the one held came from.
func (f *InstanceFile) unchanged(info fs.FileInfo) bool {
	return os.SameFile(f.id, info) && f.id.Size() == info.Size() && f.id.ModTime().Equal(info.ModTime())
}

func (f *InstanceFile) forget() { f.held, f.data, f.id = nil, nil, nil }

// written: the file already holds data as a write would leave it (a regular file, 0644, root's when Owners).
func (f *InstanceFile) written(in *box.Instance, data []byte) bool {
	if f.held != in || !bytes.Equal(f.data, data) || !f.id.Mode().IsRegular() || f.id.Mode().Perm() != 0o644 {
		return false
	}
	if !f.Owners {
		return true
	}
	uid, gid, ok := FileOwner(f.id)
	return ok && uid == 0 && gid == 0
}

func (f *InstanceFile) write(in *box.Instance) error {
	data, err := in.Marshal()
	if err != nil {
		f.forget()
		return fmt.Errorf("could not update %s: %w", f.Path, err)
	}
	if f.written(in, data) {
		return nil
	}
	f.forget()
	uid, gid := -1, -1
	if f.Owners {
		uid, gid = 0, 0
	}
	if err := f.FS.WriteFileAs(f.Path, data, 0o644, uid, gid); err != nil {
		return fmt.Errorf("could not update %s: %w", f.Path, err)
	}
	if info, err := f.FS.Lstat(f.Path); err == nil {
		f.held, f.data, f.id = in, data, info
	}
	return nil
}
