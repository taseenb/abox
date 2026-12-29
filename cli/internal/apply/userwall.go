package apply

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The agents' user manager: linger keeps user@UID.service running for the agents' user services, and
// a harness's unit can start a process there (systemd-run --user, a container's bind mount) outside its own unit's
// wall. A drop-in gives the manager, and so all it starts, the wall of a unit that belongs to no harness.

// UserWallName: the drop-in's file name in user@UID.service.d.
const UserWallName = "abox-wall.conf"

// UserWallDropIn: the agents' user manager's drop-in, uid the agents'.
func UserWallDropIn(p box.Paths, uid string) string {
	return filepath.Join(p.Systemd, "user@"+uid+".service.d", UserWallName)
}

// IsUserWallDropIn: path is a drop-in UserWallDropIn names, of any uid.
func IsUserWallDropIn(p box.Paths, path string) bool {
	dir := filepath.Dir(path)
	return filepath.Base(path) == UserWallName && filepath.Dir(dir) == filepath.Clean(p.Systemd) &&
		strings.HasPrefix(filepath.Base(dir), "user@") && strings.HasSuffix(dir, ".service.d")
}

// UserSpoolWall: the line that hides cron's and at's spool (/var/spool/cron, Debian's and Ubuntu's) from the agents'
// user manager. The manager keeps setgid and setuid (NoNewPrivileges= would break rootless containers' newuidmap), so a
// process it starts could run crontab or at, and the job that cron or atd runs then is not under the manager: it would
// read every harness's files. "-": a box with neither.
func UserSpoolWall(root string) string { return "InaccessiblePaths=-" + root + "/var/spool/cron" }

// UserWall: the drop-in's text: HarnessWall's lines, cron's and at's spool hidden (UserSpoolWall), then the manager's
// own credentials folder bound back ("-": a systemd that gives the manager none).
func UserWall(files sys.FS, p box.Paths, home, uid string) []byte {
	var b strings.Builder
	b.WriteString("# abox: the agents' user manager, and all it starts (systemd-run --user, user services and their\n" +
		"# containers), sees no harness's own files and queues no cron or at job. Written by abox on install and upgrade.\n[Service]\n")
	for _, l := range HarnessWall(files, p, home) {
		b.WriteString(l + "\n")
	}
	b.WriteString(UserSpoolWall(p.Root) + "\n")
	b.WriteString(box.CredentialsWall(p.Root, "user@"+uid+".service")[1] + "\n")
	return []byte(b.String())
}

// UserManager: what systemd says of the agents' running user manager (user@UID.service), asked once by AskUserManager.
type UserManager struct {
	// Active: it runs (active, reloading or refreshing), as systemd says
	Active bool
	// Lag: why it runs without its drop-in's wall; "" when it has it or does not run
	Lag string
	// Unknown: why systemd's answer cannot tell whether it has the wall; "" when it can
	Unknown string
}

// AskUserManager asks systemd once about the agents' user manager: a running one lags
// when systemd lists no drop-in at UserWallDropIn or says its files changed since it read them (NeedDaemonReload),
// "systemd has not read its drop-in", or when it entered its active state before the drop-in's last write, to the
// second, "it started before its drop-in was written" (a restart that failed, or none). One that does not run has no
// lag: its next start reads the drop-in. A query that fails, no state or a start time that does not parse is Unknown:
// never read as walled, and never a restart invented.
func AskUserManager(ctx context.Context, r sys.Runner, files sys.FS, p box.Paths, uid string) UserManager {
	path := UserWallDropIn(p, uid)
	info, err := files.Stat(path)
	if err != nil {
		return UserManager{Unknown: "its drop-in cannot be read"}
	}
	props := sys.UnitProps(ctx, r, "user@"+uid+".service", "ActiveState", "ActiveEnterTimestamp", "DropInPaths", "NeedDaemonReload")
	switch {
	case props == nil:
		return UserManager{Unknown: "systemd could not be asked"}
	case props["ActiveState"] == "":
		return UserManager{Unknown: "systemd gave no state"}
	case !(sys.UnitState{Active: props["ActiveState"]}).IsActive():
		return UserManager{}
	}
	m := UserManager{Active: true}
	if !slices.Contains(strings.Fields(props["DropInPaths"]), path) || props["NeedDaemonReload"] == "yes" {
		m.Lag = "systemd has not read its drop-in"
		return m
	}
	since, err := time.Parse("Mon 2006-01-02 15:04:05 MST", props["ActiveEnterTimestamp"])
	switch {
	case err != nil:
		m.Unknown = "systemd gave no start time"
	case since.Before(info.ModTime().Truncate(time.Second)):
		m.Lag = "it started before its drop-in was written"
	}
	return m
}

// MakeHiddenFolders makes the release's every harness's folders in the agents' home that are missing (the agents' own,
// 0700): a unit hides only the paths there when it starts (ext.Catalog.HiddenFolders).
func (b *Box) MakeHiddenFolders(cat ext.Catalog) error {
	home, err := b.AgentsHome()
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	for _, p := range ext.HomePaths(home.Dir, cat.HiddenFolders()) {
		if err := home.MakeMissingDir(p, 0o700); err != nil {
			return fmt.Errorf("could not make %s: %w", p, err)
		}
	}
	return nil
}

// WallUserManager writes the agents' user manager's drop-in (UserWall) when its text differs, after the harnesses'
// folders it hides (MakeHiddenFolders), and records it; said whether it wrote. No agents' uid: nothing to wall.
func (b *Box) WallUserManager() (bool, error) {
	a := b.Agents()
	if a.UID == "" {
		return false, nil
	}
	if _, err := b.S.FS.Lstat(CatalogDir(b.P.Tree)); err == nil {
		cat, _ := Catalog(b.S.FS, b.P.Tree, b.P)
		if err := b.MakeHiddenFolders(cat); err != nil {
			return false, err
		}
	}
	path := UserWallDropIn(b.P, a.UID)
	data := UserWall(b.S.FS, b.P, a.Home, a.UID)
	old, err := b.S.FS.ReadFile(path)
	changed := err != nil || !bytes.Equal(old, data)
	if changed {
		if err := b.S.FS.EnsureDir(filepath.Dir(path), 0o755); err != nil {
			return false, err
		}
		if err := b.WriteRoot(path, data, 0o644); err != nil {
			return false, err
		}
	}
	return changed, b.Record(func(in *box.Instance) error {
		in.AddFile(path, "file", "")
		return nil
	})
}
