package exttree

import (
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"sort"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Write lays the tree down in dir (which must not exist) with the box's modes, never the source's. Nothing is opened
// through a link: files are created O_NOFOLLOW in a folder Write made itself.
func Write(fsys sys.FS, dir string, t Tree, executables []string) error {
	if _, err := fsys.Lstat(dir); err == nil {
		return fmt.Errorf("%s already exists", dir)
	}
	if info, err := fsys.Lstat(filepath.Dir(dir)); err != nil || !info.IsDir() {
		return fmt.Errorf("refusing to write under %s: not a folder (a link?)", filepath.Dir(dir))
	}
	if err := fsys.EnsureDir(dir, 0o755); err != nil {
		return err
	}
	exec := map[string]bool{}
	for _, name := range executables {
		exec[path.Clean(name)] = true
	}
	names := make([]string, 0, len(t.Files))
	for name := range t.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	made := map[string]bool{".": true}
	for _, name := range names {
		var parents []string
		for d := path.Dir(name); !made[d]; d = path.Dir(d) {
			parents = append(parents, d)
		}
		for i := len(parents) - 1; i >= 0; i-- {
			if err := fsys.EnsureDir(filepath.Join(dir, filepath.FromSlash(parents[i])), 0o755); err != nil {
				return err
			}
			made[parents[i]] = true
		}
		mode := fs.FileMode(0o644)
		if exec[name] {
			mode = 0o755
		}
		if err := fsys.CreateFile(filepath.Join(dir, filepath.FromSlash(name)), t.Files[name], mode); err != nil {
			return err
		}
	}
	return nil
}
