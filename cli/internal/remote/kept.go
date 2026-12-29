package remote

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/sys"
)

// What this machine keeps for a box, beside its line in the registry: the folder ~/.abox/state/BOX (the configuration
// and the skills as last synced, and the digest of the session's preferences) and the remembered sudo password.

func keptDir(getenv func(string) string) string {
	home := getenv("HOME")
	if !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, ".abox", "state")
}

// Kept names the boxes with a folder here, registered or not.
func Kept(s sys.Session) []string {
	dir := keptDir(s.Getenv)
	if dir == "" {
		return nil
	}
	entries, err := s.FS.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() && namePattern.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	return names
}

// PurgeKept deletes what this machine keeps for a box; false: nothing was kept. The box itself is not asked or changed.
func PurgeKept(s sys.Session, name string) (bool, error) {
	if !namePattern.MatchString(name) {
		return false, fmt.Errorf("%q is not a valid box name", name)
	}
	n, _ := SudoAgent(s.Getenv).Forget(name) // best effort, as abox remove does
	forgot := n > 0
	dir := keptDir(s.Getenv)
	if dir == "" {
		return forgot, nil
	}
	dir = filepath.Join(dir, name)
	info, err := s.FS.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return forgot, nil
	case err != nil:
		return forgot, err
	case !info.IsDir():
		return forgot, fmt.Errorf("%s is not a folder, so abox did not delete it", dir)
	}
	return true, s.FS.RemoveAll(dir)
}
