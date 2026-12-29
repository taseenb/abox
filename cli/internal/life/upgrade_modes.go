package life

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// modesFile is the snapshot's record of the directory modes, which the rollback sets back.
const modesFile = "modes.json"

func (u *Upgrade) manifestDirs() []string {
	seen := map[string]bool{}
	var dirs []string
	for _, row := range box.OwnedRows(u.P, true, "root") {
		if row.Path != "" && !seen[row.Path] {
			seen[row.Path] = true
			dirs = append(dirs, row.Path)
		}
	}
	return dirs
}

func (u *Upgrade) inHome(path string) bool { return strings.HasPrefix(path, u.P.Home+"/") }

func (u *Upgrade) dirInfo(home *sys.Home, path string) (fs.FileInfo, error) {
	if !u.inHome(path) {
		return u.S.FS.Lstat(path)
	}
	if home == nil {
		return nil, fs.ErrNotExist
	}
	return home.Lstat(path)
}

func (u *Upgrade) snapshotModes(dir string) error {
	home, _ := sys.OpenHome(u.P.Home, -1, -1)
	if home != nil {
		defer func() { _ = home.Close() }()
	}
	modes := map[string]string{}
	for _, path := range u.manifestDirs() {
		if info, err := u.dirInfo(home, path); err == nil && info.IsDir() {
			modes[path] = fmt.Sprintf("%04o", uint32(info.Mode().Perm()))
		}
	}
	data, err := json.MarshalIndent(modes, "", "  ")
	if err != nil {
		return err
	}
	return u.writeRecord(filepath.Join(dir, modesFile), append(data, '\n'))
}

// restoreModes sets each directory of modesFile back to its recorded mode: only a path the manifest names, never
// through a link (one the account planted is refused and said).
func (u *Upgrade) restoreModes(dir string) bool {
	data, err := u.S.FS.ReadFile(filepath.Join(dir, modesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	var modes map[string]string
	if err != nil || json.Unmarshal(data, &modes) != nil {
		u.warn("the snapshot's directory modes cannot be read: %s/%s", dir, modesFile)
		return false
	}
	known := map[string]bool{}
	for _, path := range u.manifestDirs() {
		known[path] = true
	}
	home, _ := sys.OpenHome(u.P.Home, -1, -1)
	if home != nil {
		defer func() { _ = home.Close() }()
	}
	paths := make([]string, 0, len(modes))
	for path := range modes {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	ok := true
	for _, path := range paths {
		mode, perr := strconv.ParseUint(modes[path], 8, 32)
		if !known[path] || perr != nil || mode > 0o777 {
			u.warn("the snapshot's directory modes name %s as %q, which no manifest row allows. It was left as it is", path, modes[path])
			ok = false
			continue
		}
		if err := u.setDirMode(home, path, fs.FileMode(mode)); err != nil {
			u.warn("could not set the mode of %s back to %04o (%v)", path, mode, err)
			ok = false
		}
	}
	return ok
}

func (u *Upgrade) setDirMode(home *sys.Home, path string, mode fs.FileMode) error {
	info, err := u.dirInfo(home, path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("a symbolic link is there")
	}
	if !info.IsDir() {
		return fmt.Errorf("it is not a directory")
	}
	if info.Mode().Perm() == mode {
		return nil
	}
	if u.inHome(path) {
		return home.Chmod(path, mode)
	}
	return u.S.FS.Chmod(path, mode)
}
