package engine

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// dataDirs sets an extension's root data dirs, and those above up to /var/lib/ID or /var/backups/ID, at every call:
// root's 0700, or root:ID 0750 when its packages made group ID; an owned folder (data.owners) UID:UID 0700. Below is the
// hooks'. An own service's state folder is made so until systemd takes it at first start (stateLink); then abox changes
// nothing at or below it (a missing declared folder below is made, and the account gets it at the next start).
func (e *Extensions) dataDirs(m *ext.Manifest, dirs []string, in *box.Instance) error {
	group, mode := "root", fs.FileMode(0o700)
	if state, err := ext.StateOf(in); err == nil && slices.Contains(state[m.ID].Accounts(), m.ID) &&
		slices.ContainsFunc(ext.NamespaceAccounts(e.S.FS.ReadFile, e.P.Root, m.ID), func(a ext.NamespaceAccount) bool { return a.Group && a.Name == m.ID }) {
		group, mode = m.ID, 0o750
	}
	linked := e.stateLink(m)
	for _, dir := range dirs {
		top := dir
		for _, root := range []string{"/var/lib/" + m.ID, "/var/backups/" + m.ID} {
			if root = e.P.Root + root; dir == root || strings.HasPrefix(dir, root+"/") {
				top = root
			}
		}
		if err := e.makeRootDir(filepath.Dir(top)); err != nil {
			return err
		}
		levels := []string{top}
		if rel, err := filepath.Rel(top, dir); err == nil && rel != "." {
			for _, part := range strings.Split(rel, "/") {
				levels = append(levels, filepath.Join(levels[len(levels)-1], part))
			}
		}
		for _, d := range levels {
			var err error
			uid, own := m.DataOwner(strings.TrimPrefix(d, e.P.Root))
			switch {
			case linked != "" && (d == linked || strings.HasPrefix(d, linked+"/")):
				if !exists(e.S.FS, d) {
					err = e.S.FS.EnsureDir(d, mode)
				}
			case e.B == nil:
				err = e.S.FS.EnsureDir(d, mode)
			case own:
				err = e.B.EnsureOwnedDirID(d, uid, uid, 0o700)
			default:
				err = e.B.EnsureOwnedDir(d, "root", group, mode)
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// stateLink: m's state folder once systemd took it (/var/lib/ID a link to private/ID, a real folder); "" before. Any
// other link is not systemd's: dataDirs refuses it, as every link.
func (e *Extensions) stateLink(m *ext.Manifest) string {
	dir := m.StateDir()
	if dir == "" {
		return ""
	}
	link := e.P.Root + dir
	if info, err := e.S.FS.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		return ""
	}
	private := e.P.Root + ext.PrivateStateDir(m.ID)
	if target, err := e.S.FS.Readlink(link); err != nil || (target != "private/"+m.ID && target != private) {
		return ""
	}
	if info, err := e.S.FS.Lstat(private); err != nil || !info.IsDir() {
		return ""
	}
	return link
}

func (e *Extensions) makeRootDir(dir string) error {
	if e.B == nil {
		return sys.MkdirP(dir)
	}
	return e.RootDirs(dir)
}

func (e *Extensions) dataPath(d string) (string, error) {
	if strings.HasPrefix(d, "~/") {
		if e.B == nil {
			return "", fmt.Errorf("%s: no home for the agents' account", d)
		}
		home := e.B.Agents().Home
		if home == "" {
			return "", fmt.Errorf("%s: no home for the agents' account", d)
		}
		return filepath.Join(home, strings.TrimPrefix(d, "~/")), nil
	}
	return e.P.Root + d, nil
}
