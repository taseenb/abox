package life

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The upgrade's snapshot under /var/lib/abox/upgrades/STAMP, put back by a failed upgrade. No link is followed; the
// daemon's state, which the service account owns, goes through sys.Home.

type Upgrade struct {
	Ctx              context.Context
	S                sys.Session
	P                box.Paths
	Test             bool
	Admin, AdminHome string
	Out, Err         io.Writer
	AptBusy          func() (sys.AptHolder, bool)
	Sleep            func(time.Duration)
	// Progress shows each phase as one line (the command's steps); nil: each phase's line is written to the output.
	Progress StepProgress
	// Verbose: the target release's installer shows its whole output too (its --verbose).
	Verbose bool
	// Globals: the options a hand-over puts before the verb (-v, --client-term), so the next upgrader shows the same.
	Globals []string

	vars []string
	// lock is the apply lock, held to the end of the rollback.
	lock *sys.ApplyLock
	// log is the upgrade's log, once started: each phase's line is written there too.
	log io.Writer
	// phase: the running phase's details; failure: the first failed phase's (once one failed), for its last lines
	phase    lockedBuffer
	hasFault bool
	failure  []byte
}

func (u *Upgrade) box() *apply.Box {
	quiet := u.S
	quiet.Out, quiet.Err = io.Discard, io.Discard
	if quiet.Getenv == nil {
		quiet.Getenv = func(string) string { return "" }
	}
	return apply.New(u.Ctx, quiet, u.P, !u.Test)
}

func (u *Upgrade) out() io.Writer {
	if u.Out != nil {
		return u.Out
	}
	return u.S.Out
}

func (u *Upgrade) errw() io.Writer {
	if u.Err != nil {
		return u.Err
	}
	return u.S.Err
}

func (u *Upgrade) info(format string, args ...any) {
	fmt.Fprintf(sys.DetailsOf(u.out()), "   "+format+"\n", args...)
}

func (u *Upgrade) warn(format string, args ...any) {
	fmt.Fprintf(u.errw(), "abox: warning: "+format+"\n", args...)
}

func (u *Upgrade) now() time.Time {
	if u.S.Now != nil {
		return u.S.Now().UTC()
	}
	return time.Now().UTC()
}

func (u *Upgrade) SnapshotRoot() string { return UpgradeSnapshots(u.P) }

// UpgradeSnapshots: data, which the uninstall purges with --purge-data (they can be gigabytes).
func UpgradeSnapshots(p box.Paths) string { return filepath.Join(p.StateDir, "upgrades") }

func (u *Upgrade) StateFile() string {
	return box.AgentdStateFile(u.P, "state.json")
}

func VersionOf(files sys.FS, dir string) string {
	data, err := files.ReadFile(filepath.Join(dir, "VERSION"))
	if err != nil {
		return "unknown"
	}
	return strings.TrimRight(string(data), "\n")
}

func (u *Upgrade) unitActive(unit string) bool {
	return sys.Systemctl(u.Ctx, u.S.Runner, "is-active", "--quiet", unit) == nil
}

func (u *Upgrade) unitEnabled(unit string) bool {
	state := sys.SystemctlWord(u.Ctx, u.S.Runner, "is-enabled", unit)
	return state == "enabled" || state == "enabled-runtime"
}

func (u *Upgrade) ensureRootDir(path string, mode fs.FileMode) error {
	if err := u.S.FS.EnsureDir(path, mode); err != nil {
		return err
	}
	if !u.Test {
		if err := u.S.FS.Lchown(path, 0, 0); err != nil {
			return err
		}
	}
	return u.S.FS.Chmod(path, mode)
}

type errSnapshot struct{ msg string }

func (e errSnapshot) Error() string { return e.msg }

func (u *Upgrade) CreateSnapshot(source string) (string, error) {
	root := u.SnapshotRoot()
	stamp := u.now().Format("20060102T150405Z")
	dir := filepath.Join(root, stamp)
	if err := u.ensureRootDir(root, 0o700); err != nil {
		return "", fmt.Errorf("could not create the snapshot directory %s: %w", dir, err)
	}
	// two upgrades in the same second never share a snapshot directory
	for n := 1; ; n++ {
		err := sys.MkdirNew(dir, 0o700)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) || n > 1000 {
			return "", fmt.Errorf("could not create the snapshot directory %s", dir)
		}
		dir = filepath.Join(root, stamp+"."+strconv.Itoa(n))
	}
	u.info("snapshotting configuration, tool tree and units under %s", dir)
	if err := u.fill(source, dir); err != nil {
		var refusal errSnapshot
		if errors.As(err, &refusal) {
			fmt.Fprintf(u.errw(), "abox: %s\n", refusal.msg)
		} else {
			fmt.Fprintf(u.errw(), "abox: %v\n", err)
		}
		u.info("removing the incomplete snapshot at %s", dir)
		_ = u.S.FS.RemoveAll(dir)
		return "", errors.New("could not create the snapshot before the upgrade. Nothing was upgraded")
	}
	u.Prune()
	return dir, nil
}

func (u *Upgrade) fill(source, dir string) error {
	etc := u.P.Etc
	if real, err := u.S.FS.Resolve(etc); err == nil {
		etc = real
	}
	if err := sys.CopyTree(etc, filepath.Join(dir, "etc")); err != nil {
		return err
	}
	if err := sys.CopyTree(u.P.Tree, filepath.Join(dir, "tree")); err != nil {
		return err
	}
	if err := u.snapshotUnits(dir); err != nil {
		return err
	}
	if err := u.snapshotModes(dir); err != nil {
		return err
	}
	// the outside catalog, but not those waiting for consent
	if cat := box.OutsideCatalog(u.P); cat != "" {
		if _, err := u.S.FS.Lstat(cat); err == nil {
			if err := sys.CopyTreeBut(cat, filepath.Join(dir, "ext"), ext.StagedDir); err != nil {
				return err
			}
		}
	}
	adminBackup := ""
	adminSource := box.AdminConfigPath(u.AdminHome)
	if info, err := u.S.FS.Stat(adminSource); err == nil && info.Mode().IsRegular() {
		data, err := u.S.FS.ReadFile(adminSource)
		if err != nil {
			return err
		}
		to := filepath.Join(dir, "admin-config.json")
		uid, gid := -1, -1
		if !u.Test {
			uid, gid, _ = sys.FileOwner(info)
		}
		if err := u.S.FS.WriteFileAs(to, data, info.Mode().Perm(), uid, gid); err != nil {
			return err
		}
		if err := sys.SetModTime(to, info.ModTime()); err != nil {
			return err
		}
		adminBackup = to
	}
	// the daemon's claim state: a newer release may add fields, so a rollback restores a pair
	stateBackup, err := u.snapshotState(dir)
	if err != nil {
		return err
	}

	dumps := map[string]string{}
	if err := u.snapshotExtensionData(dir, dumps); err != nil {
		return err
	}

	var active, enabled []string
	for _, unit := range u.recordedUnits() {
		if u.unitActive(unit) {
			active = append(active, unit)
		}
		if info, err := u.S.FS.Stat(filepath.Join(u.P.Systemd, unit)); err == nil && info.Mode().IsRegular() && u.unitEnabled(unit) {
			enabled = append(enabled, unit)
		}
	}
	doc := box.UpgradeSnapshot{
		At: u.now().Format("2006-01-02T15:04:05Z"), From: VersionOf(u.S.FS, u.P.Tree), To: VersionOf(u.S.FS, source),
		Source: source, Dir: dir, AdminConfig: adminBackup, State: stateBackup, Dumps: dumps, Active: active, Enabled: enabled,
	}.Doc()
	return u.writeRecord(filepath.Join(dir, "snapshot.json"), box.Format(doc))
}

// snapshotExtensionData: a backup that fails aborts the upgrade before anything changed.
func (u *Upgrade) snapshotExtensionData(dir string, dumps map[string]string) error {
	// B: an extension's ~/ data folder is the agents' home (a harness's database)
	e := &engine.Extensions{Ctx: u.Ctx, S: u.S, P: u.P, B: u.box(), Dir: apply.CatalogDir(u.P.Tree)}
	// what the hooks say is the details (nothing to back up, a dump's size); a failure is the snapshot's error
	e.S.Out, e.S.Err = sys.DetailsOf(u.out()), sys.DetailsOf(u.out())
	e.Cat, _ = apply.CatalogAt(u.S.FS, e.Dir, u.P)
	subs, err := e.DataSubscribers()
	if err != nil {
		return errSnapshot{err.Error() + ". Nothing was upgraded"}
	}
	for _, m := range subs {
		id := m.ID
		dest := filepath.Join(dir, "data", id)
		u.info("backing up extension %s's data", id)
		switch ok, err := e.BackupData(m, dest); {
		case err != nil:
			return errSnapshot{fmt.Sprintf("could not back up extension %s's data: %v. Nothing was upgraded", id, err)}
		case ok:
			dumps[id] = dest
		default:
			u.info("extension %s had no data to back up", id)
		}
	}
	return nil
}

func (u *Upgrade) recordedUnits() []string {
	units := box.UpgradeUnits(apply.HarnessUnitsAt(u.S.FS, u.P)...)
	state, _ := (&engine.Extensions{S: u.S, P: u.P}).State()
	var theirs []string
	for _, id := range state.IDs() {
		theirs = append(theirs, state[id].All().Units...)
	}
	for _, unit := range theirs {
		if timer, ok := strings.CutSuffix(unit, ".service"); ok && (slices.Contains(theirs, timer+".timer") || slices.Contains(units, timer+".timer")) {
			continue
		}
		if !slices.Contains(units, unit) {
			units = append(units, unit)
		}
	}
	return units
}

func (u *Upgrade) writeRecord(path string, data []byte) error {
	return u.S.FS.WriteFileAs(path, data, 0o600, -1, -1)
}

func (u *Upgrade) snapshotUnits(dir string) error {
	dest := filepath.Join(dir, "units")
	if err := sys.MkdirP(dest); err != nil {
		return err
	}
	if !dirIn(u.S.FS, u.P.Systemd) {
		return nil
	}
	return walkAbox(u.S.FS, u.P.Systemd, func(path string) error {
		rel, err := filepath.Rel(u.P.Systemd, path)
		if err != nil {
			return err
		}
		to := filepath.Join(dest, rel)
		if err := sys.MkdirP(filepath.Dir(to)); err != nil {
			return err
		}
		if _, err := u.S.FS.Lstat(to); err == nil {
			return nil
		}
		return sys.CopyTree(path, to)
	})
}

func walkAbox(files sys.FS, dir string, fn func(path string) error) error {
	entries, err := files.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if strings.HasPrefix(e.Name(), "abox-") {
			if err := fn(path); err != nil {
				return err
			}
		}
		if e.IsDir() {
			if err := walkAbox(files, path, fn); err != nil {
				return err
			}
		}
	}
	return nil
}

const stateLimit = 16 << 20

// snapshotState goes through the service home: a regular file only, never through a link the account planted at it or
// above it.
func (u *Upgrade) snapshotState(dir string) (string, error) {
	home, err := sys.OpenHome(u.P.Home, -1, -1)
	if err != nil {
		return "", nil
	}
	defer func() { _ = home.Close() }()
	file := u.StateFile()
	if _, err := home.Lstat(file); err != nil {
		return "", nil
	}
	data, info, err := home.ReadRegular(file, stateLimit)
	if err != nil {
		u.warn("%s cannot be read (%v), so the snapshot does not keep it", file, err)
		return "", nil
	}
	if _, _, links, ok := sys.FileID(info); ok && links > 1 {
		u.warn("%s is a hard link, so the snapshot does not keep it", file)
		return "", nil
	}
	to := filepath.Join(dir, "state.json")
	uid, gid := -1, -1
	if !u.Test {
		if a, b, ok := sys.FileOwner(info); ok {
			uid, gid = a, b
		}
	}
	if err := u.S.FS.WriteFileAs(to, data, info.Mode().Perm(), uid, gid); err != nil {
		return "", err
	}
	if err := sys.SetModTime(to, info.ModTime()); err != nil {
		return "", err
	}
	return to, nil
}

// Prune removes old snapshots beyond UpgradeKeepSnapshots, never one `in-progress` (a rollback point).
func (u *Upgrade) Prune() {
	root := u.SnapshotRoot()
	entries, err := u.S.FS.ReadDir(root)
	if err != nil {
		return
	}
	type snap struct {
		name string
		mod  time.Time
	}
	var snaps []snap
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := u.S.FS.Lstat(filepath.Join(root, e.Name()))
		if err != nil {
			continue
		}
		snaps = append(snaps, snap{e.Name(), info.ModTime()})
	}
	sort.SliceStable(snaps, func(i, j int) bool {
		if !snaps[i].mod.Equal(snaps[j].mod) {
			return snaps[i].mod.After(snaps[j].mod)
		}
		return snaps[i].name < snaps[j].name
	})
	if len(snaps) <= box.UpgradeKeepSnapshots {
		return
	}
	for _, s := range snaps[box.UpgradeKeepSnapshots:] {
		path := filepath.Join(root, s.name)
		if data, err := u.S.FS.ReadFile(filepath.Join(path, "snapshot.json")); err == nil {
			if rec, ok := box.ReadSnapshot(data); ok && rec.Status == "in-progress" {
				continue
			}
		}
		_ = u.S.FS.RemoveAll(path) // a direct child of a root 0700 directory, by name: RemoveAll removes a link, never its target
	}
}

func (u *Upgrade) SetStatus(dir, status string) {
	u.editRecord(dir, func(data []byte) ([]byte, bool) {
		return box.SnapshotSetStatus(data, status, u.now().Format("2006-01-02T15:04:05Z"))
	})
}

func (u *Upgrade) SetField(dir, key, value string) {
	u.editRecord(dir, func(data []byte) ([]byte, bool) { return box.SnapshotSetField(data, key, value) })
}

func (u *Upgrade) editRecord(dir string, edit func([]byte) ([]byte, bool)) {
	path := filepath.Join(dir, "snapshot.json")
	info, err := u.S.FS.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	data, err := u.S.FS.ReadFile(path)
	if err != nil {
		return
	}
	out, write := edit(data)
	if !write {
		return
	}
	_ = u.writeRecord(path, out)
}
