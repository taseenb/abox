package life

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/hostpkg"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Rollback returns false when any part could not be verified, so the caller never claims a clean rollback it did not
// achieve; every failure is a warning, and the next part is still tried.
func (u *Upgrade) Rollback(dir string) bool {
	ok := true
	u.info("restoring the previous tool tree and configuration from %s", dir)
	if !dirIn(u.S.FS, filepath.Join(dir, "tree")) || !dirIn(u.S.FS, filepath.Join(dir, "etc")) {
		u.warn("the snapshot is incomplete (%s/tree or %s/etc is missing), so nothing was rolled back", dir, dir)
		return false
	}
	stop := append([]string{"abox-agentd.service"}, apply.HarnessUnitsAt(u.S.FS, u.P)...)
	stop = append(stop, "abox-web.service", "abox-backup.timer", "abox-backup.service")
	stop = append(stop, box.ScratchUnits()...)
	if entries, err := u.S.FS.ReadDir(u.P.Systemd); err == nil {
		for _, e := range entries {
			name := e.Name()
			t := e.Type()
			// the agents' user manager runs on, so the firewall stays up until it loads again below
			if name == box.FirewallUnit || !strings.HasPrefix(name, "abox-") || !(t.IsRegular() || t&os.ModeSymlink != 0) {
				continue
			}
			switch filepath.Ext(name) {
			case ".service", ".timer", ".socket", ".path":
				stop = append(stop, strings.Replace(name, "@.", "@*.", 1))
			}
		}
	}
	for _, unit := range stop {
		sys.SystemctlWarn(u.Ctx, u.S.Runner, u.warn, "stop", unit)
	}
	// must: a daemon-reload, enable or start that failed is said and fails the rollback; the next part is still tried
	must := func(args ...string) {
		if err := sys.Systemctl(u.Ctx, u.S.Runner, args...); err != nil {
			u.warn("%v", err)
			ok = false
		}
	}
	// what restoring the snapshot's files does not take back, before the files come back
	if !u.undoAdded(dir) {
		ok = false
	}

	if !sys.RestoreDir(filepath.Join(dir, "tree"), u.P.Tree) {
		u.warn("could not restore %s from %s/tree", u.P.Tree, dir)
		ok = false
	}
	if !sys.RestoreDir(filepath.Join(dir, "etc"), u.P.Etc) {
		u.warn("could not restore %s from %s/etc", u.P.Etc, dir)
		ok = false
	}
	if kept, cat := filepath.Join(dir, "ext"), box.OutsideCatalog(u.P); cat != "" && dirIn(u.S.FS, kept) && !sys.RestoreDir(kept, cat) {
		u.warn("could not restore %s from %s/ext", cat, dir)
		ok = false
	}
	if !u.restoreAdminConfig(dir) {
		ok = false
	}
	if !u.restoreState(dir) {
		ok = false
	}
	if !u.restoreModes(dir) {
		ok = false
	}
	if !u.restoreUnits(dir) {
		u.warn("the previous unit files were not restored. Install them from %s/units", dir)
		ok = false
	}
	must("daemon-reload")
	// systemd refuses a unit's sixth start in five minutes, and each failed upgrade starts some twice: this clears the counts
	_ = sys.Systemctl(u.Ctx, u.S.Runner, "reset-failed", "abox-*")

	data, _ := u.S.FS.ReadFile(filepath.Join(dir, "snapshot.json"))
	rec, _ := box.ReadSnapshot(data)
	var notActive []string
	for _, unit := range rec.Active {
		if unit == "" || !fileIn(u.S.FS, filepath.Join(u.P.Systemd, unit)) {
			continue
		}
		must("enable", unit)
		if unit == box.FirewallUnit {
			must("reload-or-restart", unit)
		} else {
			must("start", unit)
		}
		if !u.unitActive(unit) {
			notActive = append(notActive, unit)
		}
	}
	if len(notActive) > 0 {
		u.warn("restored units that did not become active: %s", strings.Join(notActive, " "))
		ok = false
	}
	restored := VersionOf(u.S.FS, u.P.Tree)
	if rec.From != "" && rec.From != "unknown" && restored != rec.From {
		u.warn("rollback restored abox %s, expected %s", restored, rec.From)
		ok = false
	}
	if box.ValidInstance(u.S.FS, u.P.Instance) == nil {
		u.warn("the restored %s is missing or invalid", u.P.Instance)
		ok = false
	}
	for _, id := range engine.ConvergeStarted(u.S.FS, dir) {
		data := rec.Dumps[id]
		if data == "" {
			continue
		}
		u.info("restoring extension %s's data from %s", id, data)
		if err := u.restoreData(id, data); err != nil {
			u.warn("could not restore extension %s's data: %v. Once the extension is running again, run sudo abox ext restore %s %s", id, err, id, data)
			ok = false
		}
	}
	return ok
}

// undoAdded undoes, newest first, each journal entry newer than the snapshot that its journal does not hold. A package
// any snapshot record holds stays, as does an account while its extension's package stays. False: an undo failed.
func (u *Upgrade) undoAdded(dir string) bool {
	ids := engine.ConvergeStarted(u.S.FS, dir)
	if len(ids) == 0 {
		return true
	}
	rel, err := filepath.Rel(u.P.Etc, u.P.Instance)
	if err != nil {
		u.warn("the instance manifest %s is not under %s. What the failed upgrade added to the extensions stays", u.P.Instance, u.P.Etc)
		return false
	}
	snapshot := filepath.Join(dir, "etc", rel)
	then, thenKept, high, err := journalsAt(u.S.FS, snapshot)
	if err != nil {
		u.warn("could not read the snapshot's %s (%v). What the failed upgrade added to the extensions stays", snapshot, err)
		return false
	}
	e := u.extensions()
	now, err := e.State()
	if err != nil {
		u.warn("could not read %s (%v). What the failed upgrade added to the extensions stays", u.P.Instance, err)
		return false
	}
	keep := ext.KeptPackages(nil, then, then.IDs())
	ok := true
	for _, id := range ids {
		before, had := then[id]
		if !had {
			before = thenKept[id]
		}
		inst := now[id]
		entries := inst.Journal.Rollback(before.Journal, high)
		if len(entries) == 0 {
			continue
		}
		var what []string
		for _, en := range entries {
			if en.Kind != ext.KindPackage || en.Data.Provenance == "created" && !keep[en.Key] { // a package that stays is not said
				what = append(what, en.Kind+" "+en.Key)
			}
		}
		if len(what) > 0 {
			u.info("undoing what the failed upgrade added to extension %s: %s", id, strings.Join(what, ", "))
		}
		if err := e.UndoEntries(id, before, inst, entries, keep); err != nil {
			u.warn("could not undo what the failed upgrade added to extension %s: %v", id, err)
			ok = false
		}
	}
	return ok
}

func journalsAt(files sys.FS, path string) (s, kept ext.State, high int64, err error) {
	data, err := files.ReadFile(path)
	if err != nil {
		return nil, nil, 0, err
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return nil, nil, 0, err
	}
	if s, kept, err = engine.RecordsOf(in); err != nil {
		return nil, nil, 0, err
	}
	return s, kept, ext.JournalSeq(in, s, kept), nil
}

func (u *Upgrade) extensions() *engine.Extensions {
	s := u.S
	s.Out, s.Err = sys.DetailsOf(u.out()), u.errw() // what the hooks say is the details; their warnings stay
	if s.Getenv == nil {
		s.Getenv = func(string) string { return "" }
	}
	b := apply.New(u.Ctx, s, u.P, !u.Test)
	e := engine.NewExtensions(u.Ctx, b, &hostpkg.Packages{Ctx: u.Ctx, S: s, P: u.P, Box: b, Inst: b.Instance, Test: u.Test})
	e.AptBusy, e.Sleep = u.AptBusy, u.Sleep
	return e
}

func (u *Upgrade) restoreData(id, dir string) error {
	s := u.S
	s.Out, s.Err = sys.DetailsOf(u.out()), u.errw() // what the hooks say is the details; their warnings stay
	if s.Getenv == nil {
		s.Getenv = func(string) string { return "" }
	}
	e := &engine.Extensions{Ctx: u.Ctx, S: s, P: u.P, B: u.box(), Dir: apply.CatalogDir(u.P.Tree)}
	cat, _ := apply.CatalogAt(s.FS, e.Dir, u.P)
	m := cat[id]
	if m == nil || m.Data == nil || m.Data.Restore == "" {
		return errors.New("the restored release has no restore hook for it")
	}
	e.Cat = cat
	_, err := e.RestoreData(m, dir)
	return err
}

// restoreAdminConfig writes the admin's config back atomically through a link the admin made, owned as the admin.
func (u *Upgrade) restoreAdminConfig(dir string) bool {
	backup := filepath.Join(dir, "admin-config.json")
	if !fileIn(u.S.FS, backup) {
		return true
	}
	target := box.AdminConfigPath(u.AdminHome)
	info, err := u.S.FS.Lstat(backup)
	if err != nil || !info.Mode().IsRegular() {
		u.warn("could not stage the admin config restore for %s", target)
		return false
	}
	data, err := u.S.FS.ReadFile(backup)
	if err != nil || !dirIn(u.S.FS, filepath.Dir(target)) {
		u.warn("could not stage the admin config restore for %s", target)
		return false
	}
	if li, err := u.S.FS.Lstat(target); err == nil && li.Mode()&os.ModeSymlink != 0 {
		if resolved, err := u.S.FS.Resolve(target); err == nil {
			target = resolved
		}
	}
	uid, gid := u.adminOwner(info)
	if err := u.S.FS.WriteFileAs(target, data, info.Mode().Perm(), uid, gid); err != nil {
		u.warn("could not restore %s", target)
		return false
	}
	_ = sys.SetModTime(target, info.ModTime())
	return true
}

// adminOwner: the admin, or the snapshot's owner when the admin cannot be looked up: never root's by default.
func (u *Upgrade) adminOwner(backup os.FileInfo) (uid, gid int) {
	if u.Test {
		return -1, -1
	}
	if u.Admin != "" {
		if e, ok := sys.LookupPasswd(u.Ctx, u.S.Runner, u.Admin); ok {
			a, aerr := strconv.Atoi(e.UID)
			b, berr := strconv.Atoi(e.GID)
			if aerr == nil && berr == nil {
				return a, b
			}
		}
	}
	if a, b, ok := sys.FileOwner(backup); ok {
		return a, b
	}
	return -1, -1
}

// restoreState puts the daemon's state back through the service home: never through a link the account planted at it
// or above it.
func (u *Upgrade) restoreState(dir string) bool {
	backup := filepath.Join(dir, "state.json")
	if !fileIn(u.S.FS, backup) {
		return true
	}
	file := u.StateFile()
	fail := func() bool {
		u.warn("could not restore %s from %s", file, backup)
		return false
	}
	info, err := u.S.FS.Lstat(backup)
	if err != nil {
		return fail()
	}
	data, err := u.S.FS.ReadFile(backup)
	if err != nil {
		return fail()
	}
	uid, gid := -1, -1
	if !u.Test {
		if a, b, ok := sys.FileOwner(info); ok {
			uid, gid = a, b
		}
	}
	home, err := sys.OpenHome(u.P.Home, uid, gid)
	if err != nil {
		return fail()
	}
	defer func() { _ = home.Close() }()
	if err := home.WriteFile(file, data, info.Mode().Perm()); err != nil {
		return fail()
	}
	_ = home.Chtimes(file, info.ModTime())
	return true
}

// restoreUnits: new units stopped and disabled, every abox-* entry removed, the snapshot's copied back and enabled.
func (u *Upgrade) restoreUnits(dir string) bool {
	src := filepath.Join(dir, "units")
	data, err := u.S.FS.ReadFile(filepath.Join(dir, "snapshot.json"))
	if err != nil || !box.SnapshotReads(data) {
		u.warn("the snapshot metadata is missing or invalid: %s/snapshot.json", dir)
		return false
	}
	if !dirIn(u.S.FS, src) {
		u.warn("the snapshot has no unit backup at %s", src)
		return false
	}
	if dirIn(u.S.FS, u.P.Systemd) {
		if entries, err := u.S.FS.ReadDir(u.P.Systemd); err == nil {
			for _, e := range entries {
				name := e.Name()
				if !strings.HasPrefix(name, "abox-") {
					continue
				}
				if ext := filepath.Ext(name); ext != ".service" && ext != ".timer" {
					continue
				}
				if _, err := u.S.FS.Stat(filepath.Join(src, name)); err != nil { // a dangling link is no unit
					if strings.Contains(name, "@.") {
						// a template: Rollback's pattern stop stopped its instances
						sys.SystemctlWarn(u.Ctx, u.S.Runner, u.warn, "disable", name)
					} else {
						sys.SystemctlWarn(u.Ctx, u.S.Runner, u.warn, "disable", "--now", name)
					}
				}
			}
		}
		var gone []string
		_ = walkAbox(u.S.FS, u.P.Systemd, func(path string) error { gone = append(gone, path); return nil })
		for _, path := range gone {
			if err := u.S.FS.RemoveAll(path); err != nil {
				return false
			}
		}
	}
	if err := sys.MkdirP(u.P.Systemd); err != nil {
		return false
	}
	if err := sys.CopyInto(src, u.P.Systemd); err != nil {
		return false
	}
	ok := true
	if err := sys.Systemctl(u.Ctx, u.S.Runner, "daemon-reload"); err != nil {
		u.warn("%v", err)
		ok = false
	}
	rec, _ := box.ReadSnapshot(data)
	for _, unit := range rec.Enabled {
		if unit == "" || !fileIn(u.S.FS, filepath.Join(u.P.Systemd, unit)) {
			continue
		}
		if err := sys.Systemctl(u.Ctx, u.S.Runner, "enable", unit); err != nil {
			u.warn("%v", err)
			ok = false
		}
	}
	return ok
}
