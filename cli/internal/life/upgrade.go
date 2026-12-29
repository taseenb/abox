package life

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext/hostcall"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// `sudo abox upgrade --source DIR [--dry-run]`: the target's own installer runs as a child for its preflight and its
// install, and the snapshot's rollback undoes a failure.

var ErrReported = errors.New("the upgrade failed (reported above)")

type Handover struct {
	Program string
	Args    []string
	Env     []string
}

type UpgradeRun struct {
	Exe     string
	Replace func(Handover) error
}

var upgradeAPILine = regexp.MustCompile(`(?m)^UPGRADE_API=([0-9]+)$`)

func UpgradeAPIOf(files sys.FS, dir string) int {
	data, err := files.ReadFile(filepath.Join(dir, "lib", "upgrade.sh"))
	if err != nil {
		return -1
	}
	m := upgradeAPILine.FindSubmatch(data)
	if m == nil {
		return -1
	}
	n, err := strconv.Atoi(string(m[1]))
	if err != nil {
		return -1
	}
	return n
}

// HandoverWanted: the target declares an UPGRADE_API at least this one and this binary is not the target's own; the
// ABOX_UPGRADE_HANDOVER guard ends the chain.
func HandoverWanted(files sys.FS, getenv func(string) string, source, exe string) bool {
	if getenv("ABOX_UPGRADE_HANDOVER") != "" {
		return false
	}
	if info, err := files.Stat(filepath.Join(source, "bin", "abox")); err != nil || !info.Mode().IsRegular() {
		return false
	}
	if UpgradeAPIOf(files, source) < box.UpgradeAPI {
		return false
	}
	realExe, err1 := files.Resolve(exe)
	realDist, err2 := files.Resolve(filepath.Join(source, "dist"))
	if err1 == nil && err2 == nil && strings.HasPrefix(realExe, realDist+string(filepath.Separator)) {
		return false
	}
	return true
}

func (u *Upgrade) Run(r UpgradeRun, source string, dry bool) error {
	manifest, err := u.S.FS.ReadFile(u.P.Instance)
	if err != nil {
		return fmt.Errorf("abox is not installed here: %s is missing. Run install.sh first", u.P.Instance)
	}
	// read strictly before anything changes: a key this release does not know stops the upgrade with the box as it was
	in, err := box.ReadInstance(manifest)
	if err != nil {
		return fmt.Errorf("%s is not a valid %s manifest (%v), so the upgrade stopped. Nothing was changed", u.P.Instance, box.InstanceSchema, err)
	}
	if info, err := u.S.FS.Stat(source); err != nil || !info.IsDir() {
		return fmt.Errorf("source directory not found: %s", source)
	}
	if abs, err := filepath.Abs(source); err == nil {
		source = abs
	}
	if info, err := u.S.FS.Stat(filepath.Join(source, "lib", "install.sh")); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%s/lib/install.sh is missing. Is the source an abox release?", source)
	}
	// root runs the source's bin/abox, its installer and its binary: nobody but root and the admin may be able to
	// change them; from here the source is its real path, the one checked
	real, err := TrustedSource(u.S.FS, u.S.Getenv, u.P.Home, source, serviceGroups(u.Ctx, u.S.Runner, u.P.User))
	if err != nil {
		return err
	}
	// as root on a box, the extensions' code reads the new tree from a sandbox of its own (SandboxReadable)
	if os.Geteuid() == 0 && u.P.Root == "" {
		if err := SandboxReadable(u.S.FS, source, real, hostcall.SandboxHomes(u.P, u.S.FS, u.S.Getenv, u.S.Runner)); err != nil {
			return err
		}
	}
	source = real
	defer u.removeTemporaryBuild()
	// the outside extensions are checked once: before a hand-over (an older release must never take over), before a
	// dry run's plan, otherwise under the lock
	if err := refuseBelowFloor(VersionOf(u.S.FS, u.P.Tree), VersionOf(u.S.FS, source)); err != nil {
		return err
	}
	if err := u.refuseRunInFlight(); err != nil {
		return err
	}
	handover := HandoverWanted(u.S.FS, u.S.Getenv, source, r.Exe)
	if handover || dry {
		if err := u.checkOutside(source); err != nil {
			return err
		}
	}
	if handover {
		u.info("handing over to the upgrader of the release being installed (%s)", VersionOf(u.S.FS, source))
		args := append(append([]string{filepath.Join(source, "bin", "abox")}, u.Globals...), "upgrade", "--source", source)
		if dry {
			args = append(args, "--dry-run")
		}
		return r.Replace(Handover{Program: "bash", Args: args, Env: []string{"ABOX_UPGRADE_HANDOVER=1"}})
	}

	u.Admin = cmp.Or(in.Admin.Name, u.S.Getenv("ABOX_ADMIN_USER"))
	u.AdminHome = cmp.Or(in.Admin.Home, u.S.Getenv("ABOX_ADMIN_HOME"))
	if u.Admin == "" {
		return errors.New("the instance manifest has no admin account")
	}
	if !filepath.IsAbs(u.AdminHome) {
		return fmt.Errorf("the instance manifest has no admin home (an absolute path, not %q)", u.AdminHome)
	}
	env := u.childEnv()
	u.vars = env

	from, to := VersionOf(u.S.FS, u.P.Tree), VersionOf(u.S.FS, source)
	if err := RefuseTooOld(from); err != nil {
		return err
	}
	if err := u.refuseFutureSchema(in); err != nil {
		return err
	}

	u.Out = u.watched(u.out())
	u.info("preflight (target release, read-only)")
	if !u.preflight(env, source, dry) {
		fmt.Fprintln(u.errw(), "abox: the new release's preflight failed. Nothing was changed.")
		u.failureDetails("")
		return ErrReported
	}

	if dry {
		u.plan(from, to, source)
		return nil
	}

	lock, err := sys.AcquireApplyLock(u.Ctx, u.P.Etc, u.S.Getenv, engine.ApplyLockWait)
	if err != nil {
		return err
	}
	defer lock.Release()
	u.lock = lock
	if err := u.checkOutside(source); err != nil {
		return err
	}
	log, logName, err := u.startLog()
	if err != nil {
		return err
	}
	u.vars = env
	defer func() { _ = log.Close() }()
	busy := u.AptBusy
	if busy == nil {
		busy = func() (sys.AptHolder, bool) { return sys.AptBusy(u.P.Root) }
	}
	if err := engine.WaitForApt(busy, sleepOr(u.Sleep), u.Ctx, u.info); err != nil {
		if errors.Is(err, sys.ErrInterrupted) {
			fmt.Fprintln(u.errw(), "abox: interrupted while waiting for apt or dpkg. Nothing was changed.")
		}
		return err
	}
	// to the end of the rollback, no signal stops this process half way: what follows runs on a context never
	// cancelled, or every systemctl of the rollback would be refused and the box left with its units stopped.
	defer guardSignals(u.errw())()
	u.Ctx = context.WithoutCancel(u.Ctx)

	u.info("upgrading abox %s -> %s", from, to)
	var dir string
	if !u.step("Snapshot", func() (bool, string) {
		if dir, err = u.CreateSnapshot(source); err != nil {
			return false, "Snapshot not taken"
		}
		return true, "Snapshot · " + dir
	}) {
		fmt.Fprintf(u.errw(), "abox: %v\n", err)
		u.failureDetails(logName)
		return ErrReported
	}
	env = append(env, engine.UpgradeSnapshotEnv+"="+dir)

	// the one Undo: the first changing step carries the snapshot's restore, so a failure after it rolls back once
	rollback := func() bool {
		u.SetStatus(dir, "failed")
		u.info("the upgrade failed. abox is rolling back to the snapshot")
		return u.step("Rolling back to abox "+from, func() (bool, string) {
			if !u.Rollback(dir) {
				return false, "Rollback incomplete"
			}
			return true, "Rolled back to abox " + from
		})
	}
	res := Steps{Out: u.out(), Now: u.S.Now}.Run([]Step{
		{Do: func() error {
			u.step("Stopping the units", func() (bool, string) { u.stopUnits(); return true, "" })
			return nil
		}, Undo: rollback},
		{Do: func() error { return u.install(env, source, to) }},
		{Do: func() error { return u.startStep(dir) }},
	})
	u.linkLatest(logName) // the installer pointed it at its own log, which this one names
	if res.Err != nil {
		if res.Undone {
			u.SetField(dir, "rollback", "ok")
		} else {
			u.SetField(dir, "rollback", "failed")
		}
		u.failed(dir, logName, from, res.Undone)
		return ErrReported
	}
	u.recordUpgrade(dir, from, to)
	u.SetStatus(dir, "ok")
	u.promptLines()
	u.info("upgrade complete: %s -> %s", from, to)
	fmt.Fprintf(u.out(), "abox %s -> %s on this box. The snapshot is kept for a rollback.\nNext: sudo abox doctor\n", from, to)
	return nil
}

// childEnv is what the target's installer inherits besides this process's environment. No colour: the children print
// through a terminal-safe writer, which turns ESC into "?".
func (u *Upgrade) childEnv() []string {
	env := []string{"ABOX_ADMIN_USER=" + u.Admin, "ABOX_ADMIN_HOME=" + u.AdminHome}
	path := u.S.Getenv("PATH")
	if strings.Trim(path, ":") == "" {
		path = defaultPath
	}
	node := filepath.Join(u.P.Tree, "node", "current", "bin")
	if info, err := u.S.FS.Stat(node); err == nil && info.IsDir() && !strings.Contains(":"+path+":", ":"+node+":") {
		path = node + ":" + path
	}
	if path != u.S.Getenv("PATH") {
		env = append(env, "PATH="+path)
	}
	return env
}

func (u *Upgrade) refuseFutureSchema(in *box.Instance) error {
	n := in.SchemaVersion
	if n < 0 {
		return fmt.Errorf("the instance manifest's schema_version is negative: %d", n)
	}
	if n > box.InstanceSchemaVersion {
		return fmt.Errorf("the instance schema %d is newer than this release supports (%d). abox does not downgrade", n, box.InstanceSchemaVersion)
	}
	if data, err := u.S.FS.ReadFile(u.P.ConfigDeployed); err == nil {
		if c := box.ConfigSchemaVersionOf(data); c > box.ConfigSchemaVersion {
			return fmt.Errorf("the configuration schema %d is newer than this release supports (%d). abox does not downgrade", c, box.ConfigSchemaVersion)
		}
	}
	return nil
}

// child runs the target release's installer in mode; verbose: its whole output (--verbose), else its step lines and a
// summary (its log keeps the rest).
func (u *Upgrade) child(env []string, source, mode string, verbose bool, out, errw io.Writer) bool {
	args := []string{filepath.Join(source, "lib", "install.sh"), "--source", source, "--admin-user", u.Admin, mode}
	if verbose {
		args = append(args, "--verbose")
	}
	c := sys.Cmd{Name: "bash", Args: args,
		Env: env, Unset: []string{"ABOX_COLOR"}, Stdin: u.S.In, Stdout: out, Stderr: errw, Timeout: sys.TimeoutHandOver}
	if f, v := u.lock.Child(); f != nil && mode != "--check" {
		c.ExtraFiles, c.Env = []*os.File{f}, append(append([]string(nil), env...), v)
	}
	res, err := u.S.Runner.Run(u.Ctx, c)
	return err == nil && res.ExitCode == 0
}

func (u *Upgrade) plan(from, to, source string) {
	w := u.S.Out
	fmt.Fprintf(w, "upgrade plan\n")
	fmt.Fprintf(w, "  from:        abox %s (%s)\n", from, u.P.Tree)
	fmt.Fprintf(w, "  to:          abox %s (%s)\n", to, source)
	fmt.Fprintf(w, "  snapshot:    %s/<UTC-stamp>/{etc,tree,units,data,ext}\n", u.SnapshotRoot())
	fmt.Fprintf(w, "  rollback:    automatic: the tree, the configuration, the units and the data of the extensions that the upgrade changed\n")
	fmt.Fprintf(w, "  doctor:      runs as the installer's last step\n")
}

const defaultPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

func (u *Upgrade) removeTemporaryBuild() {
	RemoveBootstrapBuild(u.S.FS, u.S.Getenv)
}

// RemoveBootstrapBuild removes this process's bootstrap build directory (ABOX_BINARY_BUILT, when ABOX_BINARY_BUILT_PID
// is this process): only an abox-binary.* directory holding that binary alone, never what an inherited variable names.
func RemoveBootstrapBuild(files sys.FS, getenv func(string) string) {
	built := getenv("ABOX_BINARY_BUILT")
	if built == "" || !filepath.IsAbs(built) || getenv("ABOX_BINARY_BUILT_PID") != strconv.Itoa(os.Getpid()) {
		return
	}
	dir := filepath.Dir(built)
	if !strings.HasPrefix(filepath.Base(dir), "abox-binary.") {
		return
	}
	entries, err := files.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(built) {
		return
	}
	_ = files.RemoveAll(dir)
}

func (u *Upgrade) recordUpgrade(dir, from, to string) {
	inst := &sys.InstanceFile{FS: u.S.FS, Path: u.P.Instance, Owners: !u.Test}
	at := stamp(u.S)
	if err := inst.Edit(func(in *box.Instance) error { in.RecordUpgrade(at, from, to, dir); return nil }); err != nil {
		u.warn("could not record the upgrade in %s: %v", u.P.Instance, err)
	}
}

func (u *Upgrade) promptLines() {
	set, problems, _, err := apply.ReadPrompts(u.S.FS, apply.PromptsDeployed(u.P), nil)
	if err != nil || problems != nil || set == nil || len(set.Overrides) == 0 {
		return
	}
	defaults, err := apply.PromptDefaults(u.S.FS, u.P.Tree)
	if err != nil {
		return
	}
	for _, s := range box.OverrideStates(set, defaults) {
		if s.State == box.PromptStateChanged {
			fmt.Fprintf(u.out(), "! prompt %s: abox's default changed since you edited yours. Run abox prompts diff %s --change\n",
				s.Name, s.Name)
		}
	}
}

func (u *Upgrade) stopUnits() {
	args := append([]string{"stop", "abox-agentd.service"}, apply.HarnessUnitsAt(u.S.FS, u.P)...)
	sys.SystemctlWarn(u.Ctx, u.S.Runner, u.warn, append(args, "abox-web.service")...)
}

// install runs the target release's installer under a wait that leaves no line: its own step lines are the install's.
func (u *Upgrade) install(env []string, source, to string) error {
	var err error
	u.step("Installing abox "+to, func() (bool, string) {
		u.info("installing abox %s from %s", to, source)
		lines := &stepLines{shown: u.out(), details: sys.DetailsOf(u.out())}
		ok := u.child(env, source, "--non-interactive", u.Verbose, lines, u.errw())
		lines.Flush()
		switch {
		case !ok:
			err = errors.New("the new release's installer failed")
		case u.Test && testhooks.Getenv(u.S.Getenv, "ABOX_TEST_UPGRADE_FAIL") == "1":
			u.warn("test hook: simulating a post-install verification failure")
			err = errors.New("test hook")
		}
		if err != nil {
			return false, "Installing abox " + to + " failed"
		}
		return true, ""
	})
	return err
}

func (u *Upgrade) startStep(dir string) error {
	var err error
	u.step("Starting the units", func() (bool, string) {
		if err = u.start(dir); err != nil {
			return false, "Units not all started (the warnings above)"
		}
		return true, "Units started"
	})
	return err
}

// start: daemon-reload, then each unit enabled and started; the step fails once all were tried.
func (u *Upgrade) start(dir string) error {
	b := u.box()
	if err := sys.Systemctl(u.Ctx, u.S.Runner, "daemon-reload"); err != nil {
		return err
	}
	var failed []error
	up := func(unit string) bool {
		for _, verb := range []string{"enable", "start"} {
			if err := sys.Systemctl(u.Ctx, u.S.Runner, verb, unit); err != nil {
				u.warn("%v", err)
				failed = append(failed, err)
				return false
			}
		}
		return true
	}
	// a core unit this starts is recorded, or the next apply would restart it once more; every harness's, the default's
	// first (agentd waits for its server)
	harnesses := apply.HarnessUnitsAt(u.S.FS, u.P)
	for i, harness := range harnesses {
		if !fileIn(u.S.FS, filepath.Join(u.P.Systemd, harness)) {
			continue
		}
		if up(harness) {
			b.RecordCoreUnit(harness)
		}
		if i == 0 && apply.HarnessServesPort(u.S.FS, u.P) {
			_ = b.WaitForServer(-1)
		}
	}
	if fileIn(u.S.FS, filepath.Join(u.P.Systemd, "abox-agentd.service")) && up("abox-agentd.service") {
		b.RecordCoreUnit("abox-agentd.service")
	}
	data, _ := u.S.FS.ReadFile(filepath.Join(dir, "snapshot.json"))
	rec, _ := box.ReadSnapshot(data)
	for _, unit := range rec.Active {
		if unit == "" || slices.Contains(harnesses, unit) || unit == "abox-agentd.service" {
			continue
		}
		if !fileIn(u.S.FS, filepath.Join(u.P.Systemd, unit)) {
			continue
		}
		if unit == "abox-web.service" && u.webTurnedOff() {
			continue
		}
		if up(unit) && unit == box.WebUnit {
			b.RecordCoreUnit(unit)
		}
	}
	// the admin helper's instances that failed under the release before stay failed until reset
	_ = sys.Systemctl(u.Ctx, u.S.Runner, "reset-failed", "abox-admin@*")
	if len(failed) > 0 {
		return fmt.Errorf("%d unit(s) did not start: %w", len(failed), errors.Join(failed...))
	}
	return nil
}

func (u *Upgrade) webTurnedOff() bool {
	in, err := box.LoadInstance(u.S.FS, u.P.Instance)
	return err == nil && !in.WebEnabled()
}
