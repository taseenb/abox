package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func (e *Extensions) Remove(id string, purge bool) error {
	state, err := e.State()
	if err != nil {
		return err
	}
	if _, ok := state[id]; !ok {
		if purge {
			kept := e.KeptRecords()[id]
			return e.purge(id, e.foreignNow(id, ext.RecordedOr(kept, e.Cat[id])), nil)
		}
		return fmt.Errorf("extension %s is not installed", id)
	}
	if deps := e.Cat.Dependents(id, state); len(deps) > 0 {
		return fmt.Errorf("extension %s is required by %s. Remove that extension first", id, strings.Join(deps, ", "))
	}
	others := slices.DeleteFunc(state.IDs(), func(other string) bool { return other == id })
	if err := e.remove(id, purge, ext.KeptPackages(e.Cat, state, others)); err != nil {
		return err
	}
	return e.WriteSummary()
}

// remove takes id off the box: its final backup (from the catalog's folder; skipped when the catalog lost it), then one
// replay of the journal's remove entries. What remains (purge and never entries) is the remnant, kept for a later `ext
// purge` when it holds anything a purge deletes; with purge it is purged at once.
func (e *Extensions) remove(id string, purge bool, keepPkgs map[string]bool) error {
	state, err := e.State()
	if err != nil {
		return err
	}
	inst := state[id]
	folder := e.Cat[id]
	m := ext.RecordedOr(inst, folder)
	r := inst.All()
	if folder != nil && folder.Data != nil && folder.Data.Backup != "" && !purge {
		// a removal keeps the data: a backup that cannot run is said and the removal goes on (else every later apply fails)
		switch dest, err := e.ExtensionArchive(folder, filepath.Join(FinalBackups(e.P), id), "final"); {
		case err == nil && dest == "":
			e.B.Info("final backup of %s: nothing to back up", id)
		case err == nil:
			e.B.Info("final backup of %s: %s", id, dest)
		case !errors.Is(err, sys.ErrInterrupted):
			e.B.Warn("the final backup of %s failed: %v. Its data were not moved", id, err)
		default:
			return fmt.Errorf("the final backup was interrupted, nothing was removed: %w", err)
		}
	}
	var more []ext.Entry
	if run := "/run/" + id; !inst.Journal.Has(ext.KindRunDir, run) && (e.runtimeDirOf(id, r.Units) || m != nil && len(m.Ops) > 0) {
		// made after the namespace was recorded and kept by RuntimeDirectoryPreserve=yes: left, re-adding would be refused
		more = append(more, ext.Entry{Kind: ext.KindRunDir, Key: run, Undo: ext.UndoRemove})
	}
	owned := e.ownedFolders(id, inst) // read before the units go: their text names some
	b := &undoBox{e: e, id: id, keepPkgs: keepPkgs, packages: r.Packages}
	var left ext.Installed
	if err := e.undo(id, ext.UndoRemove, false, b, more, func(s, kept ext.State, rest ext.Installed) {
		delete(s, id)
		left = remnant(rest, owned, m)
		if dirs, images, creds := left.Purges(); purge || !e.Uninstalling && len(dirs)+len(images)+len(creds) > 0 {
			kept[id] = left
		}
	}); err != nil {
		return err
	}
	e.pruneFolders(id)
	if purge {
		return e.purge(id, Foreign(r), b.keptPkgs)
	}
	if dirs, _, _ := left.Purges(); len(dirs) > 0 && !e.Uninstalling {
		e.B.Info("kept the data of %s: %s. Run sudo abox ext purge %s to delete it", id, strings.Join(dirs, " "), id)
	}
	return nil
}

// remnant: what a removal keeps of id's record: the purge and never entries, accounts staying with a package, its
// manifest (m when the record has none) and the owned folders its units made.
func remnant(rest ext.Installed, owned []string, m *ext.Manifest) ext.Installed {
	j := rest.Journal
	for _, f := range owned {
		j.Assert(entry(ext.KindFolder, f), max(j.Gen(), 1), nil)
	}
	manifest := rest.Manifest
	if len(manifest) == 0 && m != nil {
		manifest, _ = m.Canonical()
	}
	return ext.Installed{V: ext.RecordVersion, Origin: rest.Origin, Version: rest.Version, Status: ext.StatusRemoved, Digest: rest.Digest,
		Manifest: manifest, Previous: rest.Previous, Journal: j}
}

// ownedFolders: present folders of an outside extension's namespace its units name and its journal lacks, except
// /run/ID (the removal deletes it).
func (e *Extensions) ownedFolders(id string, inst ext.Installed) []string {
	if inst.Origin != ext.OriginOutside {
		return nil
	}
	present := ext.PresentFolders(e.S.FS.Lstat, e.P.Root, id)
	var out []string
	for _, f := range ext.FoldersOwned(id, &inst, present, e.unitText) {
		if slices.Contains(present, f) && ext.FolderKind(f) == ext.KindFolder && !inst.Journal.Has(ext.KindFolder, f) {
			out = append(out, f)
		}
	}
	return out
}

// purge deletes what id's remnant keeps in one replay of its purge entries: data folders, images, then the credentials
// kept with the data last (so a retry still has them); then the remnant and its final backups. keepRoot keeps data
// folders outside the agents' home (predating abox); kept names packages the removal kept whose service may still use
// those folders: they stay too, with how to delete them by hand.
func (e *Extensions) purge(id string, keepRoot bool, kept []string) error {
	b := &undoBox{e: e, id: id, keepRoot: keepRoot}
	if dirs, _, _ := e.KeptRecords()[id].Purges(); !keepRoot && len(kept) > 0 {
		root := slices.DeleteFunc(slices.Clone(dirs), func(d string) bool { return strings.HasPrefix(d, "~/") })
		if len(root) > 0 {
			e.B.Warn("kept the data of %s in %s because its packages %s stay installed and may still use it. "+
				"Once they are removed, delete it with sudo rm -rf %s",
				id, strings.Join(root, " "), strings.Join(kept, " "), strings.Join(root, " "))
		}
		b.skipRoot = true
	}
	if err := e.undo(id, ext.UndoPurge, true, b, nil, func(_, kept ext.State, _ ext.Installed) { delete(kept, id) }); err != nil {
		return err
	}
	return e.S.FS.RemoveAll(filepath.Join(FinalBackups(e.P), id))
}

// runtimeDirOf reports whether a unit has RuntimeDirectory=ID, which RuntimeDirectoryPreserve=yes keeps after stop;
// left, the namespace rule would refuse adding the extension again.
func (e *Extensions) runtimeDirOf(id string, units []string) bool {
	for _, u := range units {
		if strings.HasSuffix(u, ".service") && slices.Contains(ext.UnitFolders(id, e.unitText(u)), "/run/"+id) {
			return true
		}
	}
	return false
}

func (e *Extensions) pruneFolders(id string) {
	for _, dir := range []string{filepath.Join(e.P.Etc, "ext", id), filepath.Join(e.P.Tree, "tools", id)} {
		e.pruneEmpty(dir)
	}
}

// PruneDataParents removes the folders that the removal of id's data folder path left empty, up to /var/lib/ID or
// /var/backups/ID: abox made them for it, and a later `ext add` refuses an id whose folder is there. It stops at a folder
// that holds something or that it cannot remove, and never leaves the id's own.
func PruneDataParents(files sys.FS, root, id, path string) {
	for _, top := range []string{root + "/var/lib/" + id, root + "/var/backups/" + id} {
		if !strings.HasPrefix(path, top+"/") {
			continue
		}
		for dir := filepath.Dir(path); dir == top || strings.HasPrefix(dir, top+"/"); dir = filepath.Dir(dir) {
			info, err := files.Lstat(dir)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil || !info.IsDir() {
				return
			}
			if left, err := files.ReadDir(dir); err != nil || len(left) > 0 || files.Remove(dir) != nil {
				return
			}
		}
	}
}

func (e *Extensions) pruneEmpty(dir string) bool {
	if info, err := e.S.FS.Lstat(dir); err != nil || !info.IsDir() {
		return false
	}
	entries, err := e.S.FS.ReadDir(dir)
	if err != nil {
		return false
	}
	left := 0
	for _, entry := range entries {
		if !entry.IsDir() || !e.pruneEmpty(filepath.Join(dir, entry.Name())) {
			left++
		}
	}
	return left == 0 && e.S.FS.Remove(dir) == nil
}

// removePackages removes the packages abox created that keep does not name; apt failing is a warning. If the simulated
// removal would take another package along, they stay, named in the warning. It returns the packages it kept.
func (e *Extensions) removePackages(pkgs []ext.Package, keep map[string]bool) ([]string, error) {
	var gone []string
	for _, p := range pkgs {
		if p.Provenance == "created" && !keep[p.Name] {
			gone = append(gone, p.Name)
		}
	}
	if len(gone) == 0 {
		return nil, nil
	}
	if err := WaitForApt(e.aptBusy(), sleepOr(e.Sleep), e.Stop, e.B.Info); err != nil {
		return nil, err
	}
	sim, err := e.S.Runner.Run(e.Ctx, sys.Cmd{Name: "apt-get", Args: append([]string{"-s", "remove"}, gone...), Env: []string{"LC_ALL=C"}})
	if err != nil || !sim.OK() {
		e.B.Warn("could not simulate the removal of the packages %s, so they stay installed", strings.Join(gone, " "))
		return gone, nil
	}
	if also := alsoRemoved(string(sim.Stdout), gone); len(also) > 0 {
		e.B.Warn("kept the packages %s because removing them would also remove %s. To remove them all, run sudo apt-get remove %s",
			strings.Join(gone, " "), strings.Join(also, " "), strings.Join(gone, " "))
		return gone, nil
	}
	res, err := e.S.Runner.Run(e.Ctx, sys.Cmd{Name: "apt-get", Args: append([]string{"remove", "-y"}, gone...), Stdout: e.S.Out, Stderr: e.S.Err,
		Timeout: sys.TimeoutPackages})
	if err != nil || !res.OK() {
		e.B.Warn("could not remove the packages %s, so they stay installed", strings.Join(gone, " "))
		return gone, nil
	}
	for _, n := range gone {
		if err := e.B.Record(func(in *box.Instance) error { in.RemovePackage(n); return nil }); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func alsoRemoved(simulation string, gone []string) []string {
	var out []string
	for _, line := range strings.Split(simulation, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "Remv" {
			continue
		}
		name, _, _ := strings.Cut(f[1], ":")
		if !slices.Contains(gone, name) && !slices.Contains(gone, f[1]) {
			out = ext.Add(out, f[1])
		}
	}
	return out
}

// KeptRecords lists the remnants holding what a purge deletes.
func (e *Extensions) KeptRecords() ext.State {
	if in, err := box.LoadInstance(e.S.FS, e.P.Instance); err == nil {
		if kept, err := ext.KeptOf(in); err == nil {
			return kept
		}
	}
	return nil
}

func FinalBackups(p box.Paths) string { return box.BackupsDir(p) }

// Foreign reports whether something the extension uses predates abox (a `pre-existing` package, such as an admin's
// Docker): its data outside the agents' home is then not abox's to delete.
func Foreign(r ext.Resources) bool {
	for _, p := range r.Packages {
		if p.Provenance == "pre-existing" {
			return true
		}
	}
	return false
}

func (e *Extensions) foreignNow(id string, m *ext.Manifest) bool {
	names := []string{}
	if m != nil && m.Packages != nil {
		names = append(names, m.Packages.Apt...)
	}
	if m != nil && m.Packages != nil {
		for _, c := range m.Packages.Conflicts {
			names = append(names, c.Package)
		}
	}
	if len(names) == 0 {
		return false
	}
	if e.Pkgs == nil { // no view of the packages (the uninstall's engine): kept, to be safe
		return true
	}
	have := e.Pkgs.InstalledSet(names...)
	for _, n := range names {
		if have[n] {
			return true
		}
	}
	return false
}

// PurgeTargets lists what a purge of id deletes that is present, from its journal's purge entries: data folders (except
// those outside the agents' home when Foreign), final backups, images and sealed credentials.
func (e *Extensions) PurgeTargets(id string) (paths, images, credentials []string, err error) {
	inst := e.KeptRecords()[id]
	keepRoot := e.foreignNow(id, ext.RecordedOr(inst, e.Cat[id]))
	if state, err := e.State(); err == nil {
		if st, ok := state[id]; ok {
			inst, keepRoot = st, Foreign(st.All())
		}
	}
	dirs, refs, creds := inst.Purges()
	for _, d := range dirs {
		path, err := e.dataPath(d)
		if err != nil {
			return nil, nil, nil, err
		}
		if keepRoot && !strings.HasPrefix(d, "~/") {
			continue
		}
		if exists(e.S.FS, path) {
			paths = append(paths, path)
		}
		// an own service's state folder (/var/lib/ID is its link)
		if private := e.P.Root + ext.PrivateStateDir(id); d == "/var/lib/"+id && exists(e.S.FS, private) {
			paths = append(paths, private)
		}
	}
	if backups := filepath.Join(FinalBackups(e.P), id); exists(e.S.FS, backups) {
		paths = append(paths, backups)
	}
	if len(refs) > 0 && e.B.DockerAvailable() {
		for _, ref := range refs {
			if imageRef(ref) && e.B.ImagePresent(ref) {
				images = append(images, ref)
			}
		}
	}
	for _, name := range creds {
		if e.B.Store.Has(name) {
			credentials = append(credentials, name)
		}
	}
	return paths, images, credentials, nil
}

func (e *Extensions) removePath(path string) error {
	if err := e.S.FS.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// RemoveCredential removes a sealed credential with its extension unless the uninstall keeps credentials.
func (b *undoBox) RemoveCredential(name string) error {
	if b.e.KeepCredentials {
		return nil
	}
	return b.e.B.Store.Remove(name)
}
