package sys

import (
	"fmt"
	"os"
	"path/filepath"
)

// TakeTree gives the tree at dir, which another account filled, to uid:gid (-1 keeps the owner), and takes the write
// permission of group and others. Each folder first and then what it holds, so the account that filled it changes no name
// below once it is read. No link is followed; an entry that is not a regular file or a folder is the error. dir's own
// parent must be closed to that account.
func TakeTree(dir string, uid, gid int) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return takeEntry(root, dir, ".", uid, gid)
}

func takeEntry(root *os.Root, dir, rel string, uid, gid int) error {
	info, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	mode := info.Mode().Perm()&^0o022 | 0o600
	switch {
	case info.IsDir():
		mode |= 0o100
	case !info.Mode().IsRegular():
		return fmt.Errorf("%s is not a regular file or a folder", filepath.Join(dir, rel))
	}
	if err := root.Lchown(rel, uid, gid); err != nil {
		return err
	}
	if err := root.Chmod(rel, mode); err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	f, err := root.Open(rel)
	if err != nil {
		return err
	}
	names, err := f.Readdirnames(-1)
	_ = f.Close()
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := takeEntry(root, dir, filepath.Join(rel, name), uid, gid); err != nil {
			return err
		}
	}
	return nil
}
