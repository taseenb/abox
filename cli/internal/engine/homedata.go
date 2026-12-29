package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A data hook whose folders are in the agents' home runs as the agents, never as root: they own the folders and those
// above, so a link there would lead a root hook anywhere. Its dump folder is lent to them below a folder only root enters.

// homeData puts m's folders in the agents' home into the sandbox of its data hook role, with the agents' account. Nothing
// to do without one. A restore makes the missing folders; a link on the way to a folder is the error: systemd would bind
// what it leads to, past the folders above it that the agents may not enter.
func (e *Extensions) homeData(m *ext.Manifest, role string, s *ext.Sandbox) error {
	dirs := m.HomeDataDirs()
	if len(dirs) == 0 {
		return nil
	}
	if e.B == nil {
		return fmt.Errorf("%s: no home for the agents' account", dirs[0])
	}
	agents := e.agentsAccount()
	if agents.User == "" || agents.Group == "" {
		return errors.New("the agents' account is not on this box")
	}
	home, err := e.B.AgentsHome()
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	for _, d := range dirs {
		path, err := e.dataPath(d)
		if err != nil {
			return err
		}
		if role == ext.HookRestore {
			if err := home.MakeMissingDir(path, 0o700); err != nil {
				return fmt.Errorf("could not make %s: %w", d, err)
			}
		}
		there, err := plainFolder(home, path)
		if err != nil {
			return err
		}
		if !there && role == ext.HookRestore {
			return fmt.Errorf("could not make %s: a folder above it is not the agents'", d)
		}
		s.HomeDirs = append(s.HomeDirs, path)
	}
	s.Account = m.AgentsHook(agents.User, agents.Group)
	return nil
}

// plainFolder: whether the folder at path is there; the error when it, or one above it in the home, is a link or a file.
func plainFolder(home *sys.Home, path string) (bool, error) {
	rel, err := filepath.Rel(home.Dir, path)
	if err != nil {
		return false, err
	}
	at := home.Dir
	for _, name := range strings.Split(rel, "/") {
		at = filepath.Join(at, name)
		info, err := home.Lstat(at)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return false, nil
		case err != nil:
			return false, err
		case !info.IsDir():
			return false, fmt.Errorf("%s is not a folder (a link?). A data folder is never reached through a link", at)
		}
	}
	return true, nil
}

// lendDump gives the agents a backup's empty dump folder.
func (e *Extensions) lendDump(dest string) error {
	uid, gid, err := e.agentsIDs()
	if err != nil {
		return err
	}
	return e.B.EnsureOwnedDirID(dest, uid, gid, 0o700)
}

// takeDump makes what the hook left in dest root's before root reads it (sys.TakeTree: a link is the error).
func (e *Extensions) takeDump(dest string) error {
	if !e.B.Owners {
		return sys.TakeTree(dest, -1, -1)
	}
	return sys.TakeTree(dest, 0, 0)
}

// lendCopy is a copy of the folder src for a restore as the agents: theirs, below a folder only root enters. src stays as
// it is (an upgrade's snapshot, a folder the admin names). done removes the copy.
func (e *Extensions) lendCopy(src string) (string, func(), error) {
	uid, gid, err := e.agentsIDs()
	if err != nil {
		return "", nil, err
	}
	if src, err = filepath.Abs(src); err != nil {
		return "", nil, err
	}
	from, err := sys.OpenHome(src, -1, -1)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = from.Close() }()
	if err := e.rootsPath(from, src); err != nil {
		return "", nil, err
	}
	dir := FinalBackups(e.P)
	if err := e.RootDirs(dir); err != nil {
		return "", nil, err
	}
	if err := e.B.EnsureRootDir(dir, 0o700); err != nil {
		return "", nil, err
	}
	staging, err := backup.Staging(dir, e.S.Now())
	if err != nil {
		return "", nil, err
	}
	done := func() { _ = e.S.FS.RemoveAll(staging) }
	lent := filepath.Join(staging, "data")
	skipped, err := from.CopyOut(src, lent, -1, uid, gid)
	if err == nil && len(skipped) > 0 {
		err = fmt.Errorf("%s is not a file or a folder", skipped[0])
	}
	if err != nil {
		done()
		return "", nil, err
	}
	return lent, done, nil
}

// rootsPath: src, open as from, is not reached through a link that another account made: root would copy for the agents
// what they cannot read.
func (e *Extensions) rootsPath(from *sys.Home, src string) error {
	for d := src; d != filepath.Dir(d); d = filepath.Dir(d) {
		info, err := e.S.FS.Lstat(d)
		if err != nil {
			return err
		}
		if uid, _, ok := sys.FileOwner(info); info.Mode()&fs.ModeSymlink != 0 && (!ok || uid != 0) {
			return fmt.Errorf("%s is a link that root did not make. Name the folder itself", d)
		}
	}
	opened, err := from.Stat(src)
	if err != nil {
		return err
	}
	if named, err := e.S.FS.Stat(src); err != nil || !os.SameFile(opened, named) {
		return fmt.Errorf("%s changed while it was read", src)
	}
	return nil
}

// agentsIDs: the agents' uid and gid; -1 each where owners are not set (a test's world).
func (e *Extensions) agentsIDs() (uid, gid int, err error) {
	if e.B == nil {
		return 0, 0, errors.New("no home for the agents' account")
	}
	if !e.B.Owners {
		return -1, -1, nil
	}
	a := e.agentsAccount()
	uid, err = strconv.Atoi(a.UID)
	if err != nil || uid <= 0 {
		return 0, 0, fmt.Errorf("the agents' account %s is not on this box", a.User)
	}
	id, ok := sys.LookupGroupID(e.Ctx, e.S.Runner, a.Group)
	gid, err = strconv.Atoi(id)
	if !ok || err != nil {
		return 0, 0, fmt.Errorf("group %s does not exist", a.Group)
	}
	return uid, gid, nil
}
