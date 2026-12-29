package life

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// What every step of the uninstall removes with: the lines it says, the commands of a dry run, the paths it may remove.

func (u *Uninstall) aptRemove(names ...string) error {
	if !u.Opt.DryRun {
		busy := u.AptBusy
		if busy == nil {
			busy = func() (sys.AptHolder, bool) { return sys.AptBusy(u.P.Root) }
		}
		if err := engine.WaitForApt(busy, sleepOr(u.Sleep), u.Ctx, u.info); err != nil {
			return err
		}
	}
	return u.act("apt-get", append([]string{"remove", "-y"}, names...)...)
}

// out is where the uninstall's own lines go (what it would do, what it did): the details of a quiet output.
func (u *Uninstall) out() io.Writer { return sys.DetailsOf(u.S.Out) }

func (u *Uninstall) info(format string, args ...any) {
	fmt.Fprintf(sys.DetailsOf(u.S.Out), "   "+format+"\n", args...)
}

func (u *Uninstall) warn(format string, args ...any) {
	fmt.Fprintf(u.S.Err, "abox: warning: "+format+"\n", args...)
}

func (u *Uninstall) exists(path string) bool {
	_, err := u.S.FS.Lstat(path)
	return err == nil
}

func (u *Uninstall) existsFollowing(path string) bool {
	_, err := u.S.FS.Stat(path)
	return err == nil
}

// would: a dry run says the command and runs nothing.
func (u *Uninstall) would(name string, args ...string) bool {
	if u.Opt.DryRun {
		fmt.Fprintf(u.out(), "would: %s %s\n", name, strings.Join(args, " "))
	}
	return u.Opt.DryRun
}

func (u *Uninstall) act(name string, args ...string) error {
	if u.would(name, args...) {
		return nil
	}
	// act runs apt-get remove alone
	res, err := u.S.Runner.Run(u.Ctx, sys.Cmd{Name: name, Args: args, Stdout: u.out(), Stderr: u.S.Err, Timeout: sys.TimeoutPackages})
	if err != nil {
		return err
	}
	if !res.OK() {
		return fmt.Errorf("%s %s failed (exit %d)", name, strings.Join(args, " "), res.ExitCode)
	}
	return nil
}

// Removable: a path abox may remove, inside its own roots only: absolute, not /, no `/../`; in the test sandbox
// anything under a non-empty ABOX_ROOT (an empty root would make every absolute path removable). A link in the local
// bin is removable only when it points into the tool tree's bin.
func Removable(s sys.Session, p box.Paths, test bool, adminHome, path string) bool {
	if path == "" || !strings.HasPrefix(path, "/") || path == "/" || strings.Contains(path, "/../") || filepath.Clean(path) != path {
		return false
	}
	if test && p.Root != "" && strings.HasPrefix(path, p.Root+"/") {
		return true
	}
	under := func(dir string) bool { return dir != "" && (path == dir || strings.HasPrefix(path, dir+"/")) }
	switch {
	case under(p.Tree), under(p.Etc), under(p.LogDir), under(box.GatewayLogDir(p)), under(p.StateDir), under(p.Home),
		under(engine.FinalBackups(p)), under(box.WebStateDir(p)):
		return true
	case under(box.AgentAccountOf(p, s.Getenv, nil).Home) && agentsHomeRecorded(s, p):
		return true
	case strings.HasPrefix(path, p.Credstore+"/"):
		return true
	case path == p.Root+TmpfilesConf, path == p.Root+HarnessRunConf, under(p.Root + ext.SvcRoot), apply.IsUserWallDropIn(p, path):
		return true
	case strings.HasPrefix(path, p.Systemd+"/abox-"), path == p.Systemd+"/"+box.ExtSliceUnit:
		return true
	case path == p.LocalBin+"/abox", path == p.ComposePlugin:
		return true
	case strings.HasPrefix(path, p.LocalBin+"/"):
		target, err := s.FS.Readlink(path)
		return err == nil && strings.HasPrefix(target, p.Bin+"/")
	}
	if adminHome == "" {
		adminHome = "/nonexistent"
	}
	return path == adminHome+"/.abox" || strings.HasPrefix(path, adminHome+"/.abox/")
}

func agentsHomeRecorded(s sys.Session, p box.Paths) bool {
	in, err := box.LoadInstance(s.FS, p.Instance)
	if err != nil {
		return false
	}
	home := in.AgentAccount.Home
	return home != "" && home == box.AgentAccountOf(p, s.Getenv, nil).Home
}

// remove: under the service account's home it goes through sys.Home, so no link the account planted in a parent is
// followed.
func (u *Uninstall) remove(path string) error {
	if !Removable(u.S, u.P, u.Test, u.adminHome, path) {
		u.warn("%s is not removed, because abox did not record it or it is not safe to remove", path)
		return nil
	}
	if !u.exists(path) {
		return nil
	}
	if u.Opt.DryRun {
		fmt.Fprintf(u.out(), "would remove: %s\n", path)
		return nil
	}
	if strings.HasPrefix(path, u.P.Home+"/") {
		h, err := sys.OpenHome(u.P.Home, -1, -1)
		if err != nil {
			return err
		}
		defer h.Close()
		return h.RemoveAll(path)
	}
	return u.S.FS.RemoveAll(path)
}

func (u *Uninstall) removeFile(path string) error {
	info, err := u.S.FS.Lstat(path)
	if err != nil || info.IsDir() {
		return nil
	}
	if err := u.S.FS.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
