package life

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// devRuntime, before the accounts go: the person's units stop (box.DevUnitPrefix: the harness's server, the sessions,
// the scratch cleanup), so userdel finds no process; root's folder of each harness server's password goes; and each
// harness's session policy mount point (its session block's bind) goes when it is an empty folder, never when it holds
// anything. Every harness of the catalog counts, not only the active one: the box may have switched.
func (u *Uninstall) devRuntime() error {
	// the person's units run only on a box that records the person's account
	if pattern := box.DevUnitPrefix + "*"; u.devName != "" && !u.would("systemctl", "stop", pattern) {
		sys.SystemctlWarn(u.Ctx, u.S.Runner, u.warn, "stop", pattern)
	}
	passwords, binds := u.sessionRuntime()
	// and the folder that says which sessions are open
	for _, dir := range append(passwords, box.SessionsDir(u.P.Root)) {
		if !u.exists(dir) {
			continue
		}
		if u.Opt.DryRun {
			fmt.Fprintf(u.out(), "would remove: %s\n", dir)
		} else if err := u.S.FS.RemoveAll(dir); err != nil {
			return err
		}
	}
	for _, bind := range binds {
		mount, ok := emptyMountPoint(u.S.FS, u.P.Root+bind)
		if !ok {
			continue
		}
		if u.Opt.DryRun {
			fmt.Fprintf(u.out(), "would: rmdir %s\n", mount)
			continue
		}
		if err := u.S.FS.Remove(mount); err != nil && !errors.Is(err, fs.ErrNotExist) {
			u.warn("could not remove the empty folder %s: %v", mount, err)
		}
	}
	return nil
}

// sessionRuntime: root's password folders of the catalog's harnesses whose session declares a server, and the binds
// (/etc/NAME) of those whose session declares one, each in the harnesses' order. A catalog that holds no harness (its
// tree gone) leaves the password folders found under /run/abox (box.DevPasswordDir's dev-*) and no bind.
func (u *Uninstall) sessionRuntime() (passwords, binds []string) {
	cat, _ := apply.Catalog(u.S.FS, u.P.Tree, u.P)
	ids := cat.Harnesses()
	for _, id := range ids {
		s := cat[id].HarnessProfile().Session
		switch {
		case s == nil:
			continue
		case s.Server != nil:
			passwords = append(passwords, box.DevPasswordDir(u.P, id))
		}
		if s.Bind != "" {
			binds = append(binds, s.Bind)
		}
	}
	if len(ids) == 0 {
		passwords, _ = filepath.Glob(box.DevPasswordDir(u.P, "*"))
	}
	return passwords, binds
}

// emptyMountPoint: mount, ok only when it is an empty folder: none there, a link (not abox's) or a folder that holds
// anything is left.
func emptyMountPoint(fsys sys.FS, mount string) (string, bool) {
	info, err := fsys.Lstat(mount)
	if err != nil || !info.IsDir() {
		return "", false
	}
	if entries, err := fsys.ReadDir(mount); err != nil || len(entries) > 0 {
		return "", false
	}
	return mount, true
}
