package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The extensions' engine: each step checks the real state first and does nothing when it matches, so rerunning a failed
// apply finishes it.

type Extensions struct {
	Ctx  context.Context
	S    sys.Session
	P    box.Paths
	B    *apply.Box
	Pkgs extPackages
	Dir  string
	Cat  ext.Catalog
	// Stop is done once a signal came: commands run under sys.StopAfter with it, so apt is never killed half way.
	Stop                          context.Context
	AptBusy                       func() (sys.AptHolder, bool)
	Sleep                         func(time.Duration)
	Arch                          string
	Fetch                         func(url, dest string) error
	Uninstalling, KeepCredentials bool // KeepCredentials: a removal leaves its sealed credentials (uninstall --keep-credentials)
	// Dial reaches a provider's endpoint for its health; nil: the system's.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	cfg  *box.Config
	// lookup: the box's contracts
	lookup  ext.ContractLookup
	digests map[string]string
	hooks   int
	systemd *int
	gens    map[string]int64       // each converge under way's generation, by id
	owed    map[string][]ext.Entry // the entries each converge asserted again unchanged: stamp gives them its generation
}

// NewExtensions loads its catalog from the installed tree, never from b.Src (a temporary copy during an update): what
// the engine writes names the tree, so nothing points at a folder that goes away. The installer places the tree first.
func NewExtensions(ctx context.Context, b *apply.Box, pkgs extPackages) *Extensions {
	return &Extensions{Ctx: ctx, S: b.S, P: b.P, B: b, Pkgs: pkgs, Dir: apply.CatalogDir(b.P.Tree)}
}

func (e *Extensions) Load() error {
	cat, problems := apply.CatalogAt(e.S.FS, e.Dir, e.P)
	if problems != nil {
		for _, p := range problems {
			fmt.Fprintf(e.S.Err, "abox: %s\n", p)
		}
		return fmt.Errorf("the extension catalog %s has problems", e.Dir)
	}
	e.Cat, e.digests, e.lookup = cat, nil, nil
	return nil
}

func (e *Extensions) State() (ext.State, error) {
	data, err := e.S.FS.ReadFile(e.P.Instance)
	if err != nil {
		return ext.State{}, nil
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", e.P.Instance, err)
	}
	return ext.StateOf(in)
}

func (e *Extensions) Plan(desired ext.Desired) ([]ext.Change, error) {
	state, err := e.State()
	if err != nil {
		return nil, err
	}
	// one provider of a single contract
	if err := e.singleProviders(desired); err != nil {
		return nil, err
	}
	restarts := map[string][]string{}
	drift := func(id string) []string {
		var why []string
		if units := e.inputsDrift(id, state[id], desired[id]); len(units) > 0 {
			restarts[id] = units
			why = append(why, "its inputs changed")
		}
		return why
	}
	changes, err := ext.Plan(e.Cat, desired, state, e.missing, drift, e.digest)
	if err != nil {
		return nil, err
	}
	for i, c := range changes {
		for _, u := range restarts[c.ID] {
			changes[i].Lines = append(changes[i].Lines, "~ unit "+u+" (its inputs changed)")
		}
	}
	// an install or update whose model cannot run (the configuration's check said it first)
	if e.cfg != nil {
		refused, err := e.refused(desired, state)
		if err != nil {
			return nil, err
		}
		if len(refused) > 0 {
			return nil, fmt.Errorf("extension %s: %s", refused[0].id, refused[0].reason)
		}
	}
	return changes, nil
}

// values fills an extension's placeholders: options, the agents' home and uid.
func (e *Extensions) values(options map[string]any) ext.Values {
	agents := e.agentsAccount()
	return ext.Values{Options: options, Home: agents.Home, UID: agents.UID}
}

// Apply converges each planned change on its own: an extension's failure is recorded and collected, and the changes
// after it go on (ExtensionsFailed). The active harness's failure, one under an upgrade and a signal stop it at once.
func (e *Extensions) Apply(desired ext.Desired) error {
	changes, err := e.Plan(desired)
	if err != nil {
		return err
	}
	var failures []apply.ExtensionFailure
	for _, c := range changes {
		err := e.blocked(c, failures)
		if err == nil {
			err = e.change(c, desired)
		}
		if err == nil {
			continue
		}
		if err = e.failed(c.ID, err); e.fatal(c.ID, err) {
			return err
		}
		failures = append(failures, apply.ExtensionFailure{ID: c.ID, Err: errors.Unwrap(err)})
	}
	if err := e.checkNamespaces(); err != nil {
		return err
	}
	if err := e.refreshSandboxes(desired); err != nil {
		return err
	}
	if err := e.writeSummary(desired); err != nil {
		return err
	}
	if failures != nil {
		return &apply.ExtensionsFailed{Failures: failures}
	}
	return nil
}

// failed closes id's failed change: after a signal nothing new starts (a refused lookup is then no reason), and the
// summary drops what is no longer installed.
func (e *Extensions) failed(id string, err error) error {
	if err = e.stopped(err); errors.Is(err, sys.ErrInterrupted) {
		e.B.Warn("the change to extension %s was interrupted. Run sudo abox config sync to finish it", id)
	}
	if serr := e.pruneSummary(); serr != nil {
		e.B.Warn("could not rewrite %s: %v", SummaryFile, serr)
	}
	if oerr := e.writeOps(); oerr != nil {
		e.B.Warn("could not rewrite %s: %v", ext.OpsFile, oerr)
	}
	return fmt.Errorf("extension %s: %w", id, err)
}

// UpgradeSnapshotEnv names the upgrade's snapshot directory for its install child; its ConvergeStartedFile lists the
// extensions whose convergence started, the only ones whose data a rollback restores.
const (
	UpgradeSnapshotEnv  = "ABOX_UPGRADE_SNAPSHOT"
	ConvergeStartedFile = "converge-started"
)

// markConverging records, under an upgrade, that id's convergence starts: without it a rollback would not restore data
// the convergence may migrate, so a failed write stops the convergence.
func (e *Extensions) markConverging(id string) error {
	if e.S.Getenv == nil {
		return nil
	}
	dir := e.S.Getenv(UpgradeSnapshotEnv)
	if dir == "" {
		return nil
	}
	if !dirIn(e.S.FS, dir) {
		return fmt.Errorf("the upgrade's snapshot %s is missing, so the extensions were not changed", dir)
	}
	file := filepath.Join(dir, ConvergeStartedFile)
	data, err := e.S.FS.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if slices.Contains(strings.Fields(string(data)), id) {
		return nil
	}
	return e.S.FS.WriteFileAs(file, append(data, id+"\n"...), 0o600, -1, -1)
}

func ConvergeStarted(files sys.FS, dir string) []string {
	data, err := files.ReadFile(filepath.Join(dir, ConvergeStartedFile))
	if err != nil {
		return nil
	}
	var ids []string
	for _, id := range strings.Fields(string(data)) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// converge lays id down as its manifest says. Each step journals its effects before performing them, at a generation
// one past the journal's; once all succeed the sweep undoes what an older converge made and this one did not. An outside
// extension's present namespace folders are recorded as its own at the end, even when a step failed.
func (e *Extensions) converge(id string, options map[string]any, others []string) (err error) {
	m := e.Cat[id]
	manifest, err := m.Canonical()
	if err != nil {
		return err
	}
	digest, err := e.digest(id)
	if err != nil {
		return err
	}
	state, err := e.State()
	if err != nil {
		return err
	}
	before, update := state[id]
	accounts, present, err := e.checkAccounts(m, before, update)
	if err != nil {
		return err
	}
	folders, err := e.checkFolders(m, before, update)
	if err != nil {
		return err
	}
	gen := before.Journal.Gen() + 1
	e.converging(id, gen)
	defer e.converging(id, 0)
	// pessimistic until the end: a failing step (or Ctrl-C) leaves the record failed for the next plan; the applied manifest
	// is recorded (a failed apply's removal needs it), and as Previous until an update completes. It replaces any remnant.
	if err := e.B.Record(func(in *box.Instance) error {
		return e.edit(in, id, func(inst *ext.Installed) {
			if update && len(inst.Previous) == 0 && inst.Settled() {
				inst.Previous = inst.Manifest
			}
			inst.V, inst.Origin = ext.RecordVersion, m.Origin
			inst.Version, inst.Digest, inst.Manifest = m.Version, digest, manifest
			inst.Status = ext.StatusFailed
			if accounts != nil {
				inst.Journal.SetNames(ext.FamilyAccounts, accounts, gen, ext.AccountKind(present))
			}
			if folders != nil {
				inst.Journal.SetNames(ext.FamilyFolders, folders, gen, ext.FolderKind)
			}
			e.put(id, inst, firstEntries(inst.Journal, m)...)
		})
	}); err != nil {
		return err
	}
	if folders != nil {
		defer func() {
			if rerr := e.recordFolders(id); err == nil {
				err = rerr
			}
		}()
	}
	agents := e.B.Agents()
	vars := placeholders{options: options, home: agents.Home, uid: agents.UID}
	if m.Agents != nil && len(m.Agents.Dirs) > 0 {
		var dirs []ext.Entry
		for _, d := range m.Agents.Dirs {
			dirs = append(dirs, entry(ext.KindDir, "~/"+d))
		}
		if err := e.assert(id, dirs...); err != nil {
			return err
		}
		for _, d := range m.Agents.Dirs {
			if err := e.B.EnsureAgentsHomeDir(filepath.Join(agents.Home, d), "0755"); err != nil {
				return err
			}
		}
	}
	if len(m.Files) > 0 {
		var files []ext.Entry
		for _, f := range m.Files {
			files = append(files, entry(ext.KindFile, f.Target))
		}
		if err := e.assert(id, files...); err != nil {
			return err
		}
	}
	for _, f := range m.Files {
		if err := e.file(m, f, vars); err != nil {
			return err
		}
	}
	if m.HasPage() {
		if err := e.page(id, m); err != nil {
			return err
		}
	}
	if len(m.Credentials) > 0 {
		var creds []ext.Entry
		for _, name := range sortedKeys(m.Credentials) {
			creds = append(creds, entryWith(ext.KindCredential, name, ext.EntryData{KeepWithData: m.Credentials[name].Kept()}))
		}
		if err := e.assert(id, creds...); err != nil {
			return err
		}
	}
	for _, name := range sortedKeys(m.Credentials) {
		if err := e.credential(name, m.Credentials[name]); err != nil {
			return err
		}
	}
	// system units are written first and started once their packages and images are on the box
	in, err := e.renderInput(m, options, true)
	if err != nil {
		return err
	}
	units, changed, err := e.writeUnits(id, m, in)
	if err != nil {
		return err
	}
	// the packages before the units they ship and the services that run them
	if m.Packages != nil && len(m.Packages.Apt) > 0 {
		// apt's effects are the extension's even when it failed half way: the next apply must not take them for another's
		err := e.packages(id, m.Packages)
		if rerr := e.recordAccounts(m); err == nil {
			err = rerr
		}
		if err != nil {
			return err
		}
	}
	if m.Packages != nil && len(m.Packages.Npm) > 0 {
		if err := e.npm(id, m.Packages.Npm); err != nil {
			return err
		}
	}
	// the images before the services: the data hooks have no network
	if err := e.pullImages(m); err != nil {
		return err
	}
	if err := e.packagedUnits(id, m); err != nil {
		return err
	}
	if err := e.subids(id, m); err != nil {
		return err
	}
	// a started unit whose inputs changed (re-sealed credential, new release) restarts like a changed one; inputs are
	// read just before the units start
	inputs, err := e.startedInputs(id, m, units)
	if err != nil {
		return err
	}
	if changed, err = e.restarts(m, changed, ext.InputsChanged(before.Inputs, inputs)); err != nil {
		return err
	}
	if err := e.startUnits(m, changed); err != nil {
		return err
	}
	if len(inputs)+len(before.Inputs) > 0 {
		if err := e.update(id, func(inst *ext.Installed) { inst.Inputs = inputs }); err != nil {
			return err
		}
	}
	if err := e.agentsServices(id, m, in); err != nil {
		return err
	}
	if len(m.StartedUnits())+len(m.AgentsServiceUnits()) > 0 {
		if err := e.waitHealthy(m, options, changed); err != nil {
			return err
		}
	}
	// harness plugins after the packages: a pin is recorded (and listed by the harness) only once its runtime imports
	if err := e.plugins(id, m); err != nil {
		return err
	}
	if len(m.Skills) > 0 {
		var skills []ext.Entry
		for _, name := range m.Skills {
			skills = append(skills, entry(ext.KindSkill, name))
		}
		if err := e.assert(id, skills...); err != nil {
			return err
		}
	}
	if a := m.Agents; a != nil && (len(a.Path) > 0 || len(a.Env) > 0) {
		resolved, err := e.agents(a, vars)
		if err != nil {
			return err
		}
		if err := e.assert(id, entryWith(ext.KindAgents, ext.AgentsKey, ext.EntryData{Path: resolved.Path, Env: resolved.Env})); err != nil {
			return err
		}
	}
	if err := e.convergeDev(id, m, options); err != nil {
		return err
	}
	if update {
		if err := e.movedPlugins(before.Before(), m); err != nil {
			return err
		}
	}
	if err := e.stamp(id); err != nil {
		return err
	}
	if err := e.sweep(id, gen, m, others); err != nil {
		return err
	}
	return e.update(id, func(inst *ext.Installed) {
		inst.OptionsHash = ext.Hash(options)
		inst.Status = ext.StatusInstalled
		inst.Previous = nil
	})
}

// firstEntries: what a converge's first step asserts besides the namespace: m's data folders, images and Compose
// project, and the apt sources an earlier converge wrote (only a removal takes them off).
func firstEntries(j ext.Journal, m *ext.Manifest) []ext.Entry {
	var out []ext.Entry
	for _, d := range m.DataDirs() {
		uid, _ := m.DataOwner(d)
		out = append(out, entryWith(ext.KindDataDir, d, ext.EntryData{Owner: uid}))
	}
	for _, ref := range m.ImageRefs() {
		out = append(out, entry(ext.KindImage, ref))
	}
	if project := m.ComposeProject(); project != "" {
		out = append(out, entry(ext.KindCompose, project))
	}
	for _, en := range j {
		if en.Kind == ext.KindAptSource && !en.Data.Left {
			out = append(out, en)
		}
	}
	return out
}

func others(desired ext.Desired, id string) []string {
	return slices.DeleteFunc(sortedKeys(desired), func(other string) bool { return other == id })
}

func (e *Extensions) digest(id string) (string, error) {
	if d, ok := e.digests[id]; ok {
		return d, nil
	}
	m := e.Cat[id]
	if m == nil {
		return "", fmt.Errorf("extension %s is not in the catalog", id)
	}
	d, err := ext.TreeDigest(e.S.FS, m.Dir)
	if err != nil {
		return "", err
	}
	if e.digests == nil {
		e.digests = map[string]string{}
	}
	e.digests[id] = d
	return d, nil
}
