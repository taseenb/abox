package engine

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The engine's side of the effect journal (ext/journal.go): each converge step adds its new or changed entries before
// performing them, at the converge's generation, in one read-modify-write; existing entries get the generation in one
// write before the sweep, which then undoes what an older converge made and this one did not.

// converging sets id's converge generation (0: none under way).
func (e *Extensions) converging(id string, gen int64) {
	if e.gens == nil {
		e.gens = map[string]int64{}
	}
	delete(e.owed, id)
	if gen == 0 {
		delete(e.gens, id)
		return
	}
	e.gens[id] = gen
}

// genOf: the generation id's entries are asserted at (its converge's, else the journal's own).
func (e *Extensions) genOf(id string, j ext.Journal) int64 {
	if gen := e.gens[id]; gen != 0 {
		return gen
	}
	return max(j.Gen(), 1)
}

// put asserts entries in id's record at its converge's generation; the write numbers new ones. An entry already there
// keeps its place and is owed the generation (stamp writes it).
func (e *Extensions) put(id string, inst *ext.Installed, entries ...ext.Entry) {
	gen := e.genOf(id, inst.Journal)
	for _, en := range entries {
		if e.gens[id] != 0 && inst.Journal.Holds(en) {
			if e.owed == nil {
				e.owed = map[string][]ext.Entry{}
			}
			e.owed[id] = append(e.owed[id], en)
			continue
		}
		inst.Journal.Assert(en, gen, nil)
	}
}

// stamp gives the entries re-asserted unchanged by id's converge its generation, in one write.
func (e *Extensions) stamp(id string) error {
	owed, gen := e.owed[id], e.gens[id]
	if len(owed) == 0 {
		return nil
	}
	if err := e.update(id, func(inst *ext.Installed) {
		for _, en := range owed {
			if i := inst.Journal.Index(en.Kind, en.Key); i >= 0 {
				inst.Journal[i].Gen = max(inst.Journal[i].Gen, gen)
			}
		}
	}); err != nil {
		return err
	}
	delete(e.owed, id)
	return nil
}

// assert journals entries ahead of their effects in one read-modify-write, with the global records of units and files
// of the box's own trees (uninstall's verify pass reads those).
func (e *Extensions) assert(id string, entries ...ext.Entry) error {
	return e.B.Record(func(in *box.Instance) error {
		for _, en := range entries {
			switch en.Kind {
			case ext.KindUnit:
				in.AddUnit(en.Key)
			case ext.KindFile:
				if t, path, err := e.resolve(en.Key); err == nil && t.Root != "~" {
					in.AddFile(path, "file", "")
				}
			}
		}
		return e.edit(in, id, func(inst *ext.Installed) { e.put(id, inst, entries...) })
	})
}

func entry(kind, key string) ext.Entry { return ext.Entry{Kind: kind, Key: key} }

func entryWith(kind, key string, data ext.EntryData) ext.Entry {
	return ext.Entry{Kind: kind, Key: key, Data: data}
}

// sweep, after id's converge at gen succeeded, undoes (newest first, by tier) the entries an older converge made and
// this one did not re-assert, saying those left because only a purge or nothing undoes them. This is how an update drops
// what the new manifest no longer declares.
func (e *Extensions) sweep(id string, gen int64, m *ext.Manifest, others []string) error {
	state, err := e.State()
	if err != nil {
		return err
	}
	inst := state[id]
	undo, left := inst.Journal.Sweep(gen)
	if len(undo)+len(left) == 0 {
		return nil
	}
	b := &undoBox{e: e, id: id, rest: inst.Journal.Without(undo), keepPkgs: ext.KeptPackages(e.Cat, state, others), keep: m}
	done, runErr := (&ext.Replay{Box: b}).Run(undo)
	if runErr == nil {
		for _, l := range left {
			switch l.Kind {
			case ext.KindCredential:
				e.B.Info("kept the credential %s with the data of %s, which no longer declares it", l.Key, id)
			case ext.KindDir:
				e.B.Info("kept %s, because %s no longer declares it", l.Key, id)
			case ext.KindDataDir:
				e.B.Info("kept the data %s, because %s no longer declares it. Run sudo abox ext purge %s to delete it", l.Key, id, id)
			}
		}
	} else {
		left = nil
	}
	if err := e.B.Record(func(in *box.Instance) error {
		forgetAll(in, b.forget)
		return e.edit(in, id, func(i *ext.Installed) {
			i.Journal = i.Journal.Without(done)
			i.Journal.MarkLeft(left)
		})
	}); err != nil {
		return err
	}
	return runErr
}

// undo is one replay of id's journal (its record's, or its remnant's with kept): the entries phase undoes, newest first
// by tier, plus what no entry names (a unit's /run/ID). One write then forgets the global records of what went and
// removes the undone entries, except those b kept (an account staying with a package). On failure, the entries not
// undone stay for the retry (every inverse is idempotent). Once all are undone, then (if not nil) sets the records.
func (e *Extensions) undo(id, phase string, kept bool, b *undoBox, more []ext.Entry, then func(s, kept ext.State, left ext.Installed)) error {
	s, k, err := e.records()
	if err != nil {
		return err
	}
	rec := s[id]
	if kept {
		rec = k[id]
	}
	entries := rec.Journal.Phase(phase)
	entries = ext.UndoOrder(append(entries, more...))
	b.rest = rec.Journal.Without(entries)
	done, runErr := (&ext.Replay{Box: b}).Run(entries)
	undone := slices.DeleteFunc(done, func(en ext.Entry) bool {
		return (en.Kind == ext.KindAccount || en.Kind == ext.KindGroup) && slices.Contains(b.stays, en.Key)
	})
	if err := e.B.Record(func(in *box.Instance) error {
		forgetAll(in, b.forget)
		s, k, err := RecordsOf(in)
		if err != nil {
			return err
		}
		at := s
		if kept {
			at = k
		}
		left, ok := at[id]
		if ok {
			left.Journal = left.Journal.Without(undone)
			at[id] = left
		}
		if runErr == nil && then != nil {
			then(s, k, left)
		}
		return writeRecords(in, s, k)
	}); err != nil {
		return err
	}
	return runErr
}

func (e *Extensions) records() (s, kept ext.State, err error) {
	data, err := e.S.FS.ReadFile(e.P.Instance)
	if err != nil {
		return ext.State{}, ext.State{}, nil
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot read %s: %w", e.P.Instance, err)
	}
	return RecordsOf(in)
}

// UndoEntries undoes id's journal entries (newest first) through the engine's own operations: before is the record
// whose manifest stays declared, now the record holding the entries; a package in keep stays (another record holds it),
// as do an extension's accounts while one of its packages stays installed.
func (e *Extensions) UndoEntries(id string, before, now ext.Installed, entries []ext.Entry, keep map[string]bool) error {
	b := &undoBox{e: e, id: id, keep: ext.RecordedOr(before, nil), rest: now.Journal.Without(entries), keepPkgs: keep,
		packages: now.All().Packages}
	_, err := (&ext.Replay{Box: b}).Run(entries)
	return err
}

// undoBox is the box a replay acts on (ext.Undoer).
type undoBox struct {
	e        *Extensions
	id       string
	keep     *ext.Manifest // what stays declared: its plugins' folders stay
	rest     ext.Journal   // the journal but what the replay undoes
	keepPkgs map[string]bool
	// packages: the extension's packages; while one stays installed, its accounts stay too
	packages []ext.Package
	// keepRoot keeps data folders outside the agents' home (what the extension uses predates abox); skipRoot does not
	// say them (a purge said them once)
	keepRoot, skipRoot bool
	forget             []func(in *box.Instance) // the global records of what went, written once with the journal
	kept               bool                     // the accounts were kept (said once)
	stays              []string                 // the accounts and groups kept: their entries stay
	keptPkgs           []string                 // the packages it meant to remove and kept
	docker             *bool                    // Docker answers (asked once)
}

func (b *undoBox) Systemctl(user bool, args ...string) error {
	if user {
		if !b.e.asAgents(args...) {
			return fmt.Errorf("systemctl --user %s failed", strings.Join(args, " "))
		}
		return nil
	}
	return sys.Systemctl(b.e.Ctx, b.e.S.Runner, args...)
}

// agentsHome: the agents' home, nil when gone.
func (b *undoBox) agentsHome() (*sys.Home, error) {
	dir := b.e.B.Agents().Home
	if dir == "" {
		return nil, nil
	}
	if _, err := b.e.S.FS.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b.e.B.AgentsHome()
}

func (b *undoBox) RemoveUnit(user bool, unit string) error {
	if user {
		// stopped at removal, not deferred: a restart owed to the runs goes with it
		b.e.B.ForgetOwed(apply.OwedUnit{Unit: unit, As: ext.AsAgents})
		home, err := b.agentsHome()
		if err != nil || home == nil {
			return err
		}
		defer func() { _ = home.Close() }()
		err = home.Remove(filepath.Join(b.e.B.Agents().Home, ".config", "systemd", "user", unit))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := b.e.removePath(filepath.Join(b.e.P.Systemd, unit)); err != nil {
		return err
	}
	b.forget = append(b.forget, func(in *box.Instance) { in.RemoveUnit(unit) })
	return nil
}

func (b *undoBox) RemoveTarget(target string) error {
	t, path, err := b.e.resolve(target)
	if err != nil {
		return err
	}
	if t.Root == "~" {
		home, err := b.agentsHome()
		if err != nil || home == nil {
			return err
		}
		defer func() { _ = home.Close() }()
		if err := home.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := b.e.removePath(path); err != nil {
		return err
	}
	b.forget = append(b.forget, func(in *box.Instance) { in.RemoveFile(path) })
	return b.pruneUnder(target, path)
}

// pruneUnder removes the empty subfolders a page's removed files leave (the journal names files, not their folders);
// the page's own folder stays (it has its own entry).
func (b *undoBox) pruneUnder(target, path string) error {
	rel, ok := strings.CutPrefix(target, ext.PagesRoot+"/")
	id, _, nested := strings.Cut(rel, "/")
	if !ok || !nested {
		return nil
	}
	top, err := b.e.pageDir(id)
	if err != nil {
		return err
	}
	for dir := filepath.Dir(path); dir != top && strings.HasPrefix(dir, top+string(filepath.Separator)); dir = filepath.Dir(dir) {
		if left, err := b.e.S.FS.ReadDir(dir); err != nil || len(left) > 0 {
			return nil
		}
		if err := b.e.S.FS.Remove(dir); err != nil {
			return err
		}
	}
	return nil
}

func (b *undoBox) RemoveFile(path string) error { return b.e.removePath(path) }

func (b *undoBox) RemoveBoxPath(path string) error { return b.e.S.FS.RemoveAll(b.e.P.Root + path) }

func (b *undoBox) RemovePage(id string) error {
	dir, err := b.e.pageDir(id)
	if err != nil {
		return err
	}
	return b.e.S.FS.RemoveAll(dir)
}

func (b *undoBox) RemoveHomePath(path string) error {
	home, err := b.agentsHome()
	if err != nil || home == nil {
		return err
	}
	defer func() { _ = home.Close() }()
	return home.RemoveAll(ext.InHome(b.e.B.Agents().Home, path))
}

func (b *undoBox) RemoveData(dir string) error {
	switch {
	case strings.HasPrefix(dir, "~/"):
		return b.RemoveHomePath(dir)
	case b.keepRoot:
		b.e.B.Info("kept %s: what %s uses was on this box before abox", dir, b.id)
		return nil
	case b.skipRoot:
		return nil
	}
	path, err := b.e.dataPath(dir)
	if err != nil {
		return err
	}
	if err := b.e.S.FS.RemoveAll(path); err != nil {
		return err
	}
	if dir == "/var/lib/"+b.id {
		// an own service's state folder: systemd keeps it there, /var/lib/ID is only its link
		return b.e.S.FS.RemoveAll(b.e.P.Root + ext.PrivateStateDir(b.id))
	}
	PruneDataParents(b.e.S.FS, b.e.P.Root, b.id, path)
	return nil
}

func (b *undoBox) KeepsPackage(name string) bool { return b.keepPkgs[name] }

// RemovePackages removes the packages in one apt-get, in install order (for the log).
func (b *undoBox) RemovePackages(names []string) error {
	pkgs := make([]ext.Package, 0, len(names))
	for _, n := range slices.Backward(names) {
		pkgs = append(pkgs, ext.Package{Name: n, Provenance: "created"})
	}
	kept, err := b.e.removePackages(pkgs, nil)
	b.keptPkgs = append(b.keptPkgs, kept...)
	return err
}

// Account reports whether the namespace has a system account and group of that name (never a person's or root's).
func (b *undoBox) Account(name string) (account, group bool) {
	for _, a := range ext.NamespaceAccounts(b.e.S.FS.ReadFile, b.e.P.Root, b.id) {
		if a.Name == name && a.ID != 0 && a.ID < 1000 {
			account, group = account || !a.Group, group || a.Group
		}
	}
	return account, group
}

// DeleteAccount deletes a system account or group unless a package of the extension stays installed; a failure is
// said and it stays.
func (b *undoBox) DeleteAccount(name string, group bool) error {
	pkgs := b.packages
	if pkgs == nil {
		pkgs = (ext.Installed{Journal: b.rest}).All().Packages
	}
	var have map[string]bool
	if b.e.Pkgs != nil {
		var names []string
		for _, p := range pkgs {
			names = append(names, p.Name)
		}
		have = b.e.Pkgs.InstalledSet(names...)
	}
	for _, p := range pkgs {
		if b.e.Pkgs == nil || have[p.Name] {
			if !b.kept {
				b.e.B.Info("kept the accounts of %s, because the package %s stays installed", b.id, p.Name)
				b.kept = true
			}
			b.stays = append(b.stays, name)
			return nil
		}
	}
	acc := sys.Accounts{R: b.e.S.Runner}
	del, what := acc.DeleteSystem, "account"
	if group {
		del, what = acc.DeleteGroup, "group"
	}
	if ok, said := del(b.e.Ctx, name); !ok {
		b.e.B.Warn("could not delete the %s %s of %s: %s", what, name, b.id, said)
		b.stays = append(b.stays, name)
	}
	return nil
}

// imageRef: ref reaches docker as an image, never as an option.
func imageRef(ref string) bool {
	return ref != "" && !strings.HasPrefix(ref, "-") && !strings.ContainsAny(ref, " \t\n")
}

// pullWaits: pauses before retrying a failed pull (a registry's passing failure is not the box's).
var pullWaits = []time.Duration{5 * time.Second, 15 * time.Second}

// pullImages pulls m's missing images before the services (the data hooks have no network), retrying after each of
// pullWaits, then failing with the image's name.
func (e *Extensions) pullImages(m *ext.Manifest) error {
	sleep := sleepOr(e.Sleep)
	for _, ref := range m.ImageRefs() {
		if e.B.ImagePresent(ref) {
			continue
		}
		for attempt := 0; ; attempt++ {
			e.B.Info("pulling %s", ref)
			res, err := e.S.Runner.Run(e.Ctx, sys.Cmd{Name: "docker", Args: []string{"pull", "--quiet", ref}, Stdout: io.Discard, Stderr: e.S.Err,
				Timeout: sys.TimeoutImagePull})
			if err != nil {
				return e.stopped(fmt.Errorf("docker pull %s: %w", ref, err))
			}
			if res.OK() {
				break
			}
			if attempt == len(pullWaits) {
				return fmt.Errorf("could not pull the image %s. Check access to the registry and the free disk space", ref)
			}
			e.B.Info("the pull failed. Trying again in %d s", int(pullWaits[attempt]/time.Second))
			sleep(pullWaits[attempt])
		}
	}
	return nil
}

// dockerUp: Docker answers (asked once per replay).
func (b *undoBox) dockerUp() bool {
	if b.docker == nil {
		up := b.e.B.DockerAvailable()
		b.docker = &up
	}
	return *b.docker
}

func (b *undoBox) RemoveImage(ref string) {
	if !imageRef(ref) || !b.dockerUp() || !b.e.B.ImagePresent(ref) {
		return
	}
	if res, err := b.e.S.Runner.Run(b.e.Ctx, sys.Cmd{Name: "docker", Args: []string{"rmi", ref}, Quiet: true}); err != nil || !res.OK() {
		b.e.B.Warn("could not remove the image %s. Once nothing uses it, remove it with docker rmi %s", ref, ref)
	}
}

func (b *undoBox) KeepsPluginDir(dir string) bool {
	if slices.Contains(b.keep.PluginPaths(), dir) {
		return true
	}
	return slices.ContainsFunc(b.rest, func(en ext.Entry) bool { return en.Kind == ext.KindPlugin && en.Data.Dir == dir })
}

func (b *undoBox) RemovePluginCache() error {
	if slices.ContainsFunc(b.rest, func(en ext.Entry) bool { return en.Kind == ext.KindPlugin }) {
		return nil
	}
	if cache := box.ExtensionCache(b.e.P, b.id); exists(b.e.S.FS, cache) {
		return b.e.S.FS.RemoveAll(cache)
	}
	return nil
}

func (b *undoBox) Info(format string, args ...any) { b.e.B.Info(format, args...) }

func (b *undoBox) Warn(format string, args ...any) { b.e.B.Warn(format, args...) }
