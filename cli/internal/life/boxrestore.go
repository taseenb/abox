package life

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/skills"
	"github.com/taseenb/abox/cli/internal/sys"
)

const agentdUnit = "abox-agentd.service"

// BoxRestore is `abox restore`: a whole-box archive put back. A failed part does not stop the others. Each part is a
// line of Progress; what came back and what stayed are the details, what did not come back a warning.
type BoxRestore struct {
	Ctx       context.Context
	S         sys.Session
	P         box.Paths
	B         *apply.Box
	AdminHome string
	// Archive is the archive; "" is the newest in FinalBackups(P).
	Archive string
	DryRun  bool
	// Apply is `config sync` under the held lock; nil is ApplyLocked with the admin's configuration.
	Apply func() error
	// Progress shows a line per part (nil: none, the details say it all).
	Progress ArchiveProgress
	// Hint is the command that reaches this box where the user typed it ("" is "sudo abox ").
	Hint string

	opened  *backup.Archive
	told    bool
	staging string
	// back came back from the archive; kept was already here and stays (a credential), the archive's left unused
	back, kept, notBack, fails []string
}

func (k *BoxRestore) info(format string, args ...any) {
	fmt.Fprintf(sys.DetailsOf(k.S.Out), "   "+format+"\n", args...)
}

func (k *BoxRestore) now() time.Time {
	if k.S.Now != nil {
		return k.S.Now().UTC()
	}
	return time.Now().UTC()
}

// hint: the command prefix the next steps are said with.
func (k *BoxRestore) hint() string {
	if k.Hint == "" {
		return "sudo abox "
	}
	return k.Hint
}

// Paused is the line that names what to run after a restore: the box stays on standby until then.
func (k *BoxRestore) Paused() string {
	return "the box is on standby: " + k.hint() + "doctor, then " + k.hint() + "standby off"
}

// Run restores the archive (Open's, opened first when it was not): pause, each part, config sync, agentd. A dry run
// tells what the archive holds and changes nothing.
func (k *BoxRestore) Run() error {
	a, err := k.Open()
	if err != nil {
		return err
	}
	if k.DryRun {
		k.Tell(k.S.Out, a)
		fmt.Fprintln(k.S.Out, "dry run: nothing was changed")
		return nil
	}
	if !k.told {
		k.Tell(sys.DetailsOf(k.S.Out), a)
	}
	lock, err := sys.AcquireApplyLock(k.Ctx, k.P.Etc, k.S.Getenv, engine.ApplyLockWait)
	if err != nil {
		return err
	}
	defer lock.Release()
	step(k.Progress, "Putting the box on standby", func() (bool, string) {
		if err = k.S.FS.WriteFile(k.P.Paused, nil, 0o644); err != nil {
			err = fmt.Errorf("could not put the box on standby (%s): %w", k.P.Paused, err)
			return false, "the box is not on standby"
		}
		if !k.recorded("agentd", "`sudo systemctl stop "+agentdUnit+"`", sys.Systemctl(k.Ctx, k.S.Runner, "stop", agentdUnit)) {
			return false, "the box is on standby, but agentd did not stop"
		}
		return true, "box on standby, agentd stopped"
	})
	if err != nil {
		return err
	}

	dir := engine.FinalBackups(k.P)
	e := &engine.Extensions{Ctx: k.Ctx, S: k.S, P: k.P, B: k.B}
	if err := e.RootDirs(dir); err != nil {
		return err
	}
	if err := k.B.EnsureRootDir(dir, 0o700); err != nil {
		return err
	}
	if k.staging, err = backup.Staging(dir, k.now()); err != nil {
		return err
	}
	defer k.S.FS.RemoveAll(k.staging)
	step(k.Progress, "Unpacking the archive", func() (bool, string) {
		if err = a.Extract(k.staging); err != nil {
			return false, "the archive did not unpack"
		}
		return true, ""
	})
	if err != nil {
		return fmt.Errorf("cannot extract %s: %w", a.Path, err)
	}

	m := a.Manifest
	whole := "`sudo abox restore " + a.Path + "`"
	if len(m.Credentials) > 0 {
		k.part("Restoring the credentials", "credentials", whole, func() error { return k.credentials(m) })
	}
	if _, ok := m.Part("abox/admin"); ok {
		k.part("Restoring the admin's files", "the admin's configuration, prompts and admin files", whole, k.admin)
	}
	if _, ok := m.Part("abox/catalog"); ok {
		k.part("Restoring the outside catalog", "the outside catalog", whole, k.catalog)
	}
	k.info("config sync")
	configApply := k.Apply
	if configApply == nil {
		configApply = func() error { return engine.ApplyLocked(k.Ctx, k.B, box.AdminConfigPath(k.AdminHome)) }
	}
	k.part("Applying the configuration (config sync)", "config sync", "`sudo abox config sync`", configApply)
	if _, ok := m.Part("abox/skills"); ok { // after config sync: the extensions' skills are in the store by now
		k.part("Restoring the admin's skills", "the admin's skills", whole, k.skills)
	}
	for _, p := range m.Parts {
		if p.Ext != nil {
			k.part("Restoring extension "+p.Ext.ID+"'s data", "extension "+p.Ext.ID+"'s data",
				"`sudo abox ext restore "+p.Ext.ID+" "+a.Path+"`", func() error { return k.extension(p.Ext.ID) })
		}
	}
	if _, ok := m.Part("abox/agentd"); ok {
		k.part("Restoring agentd's state", "agentd's state", whole, k.agentd)
	}
	for _, p := range m.Parts {
		if p.Ext == nil && !slices.Contains(restoredParts, p.Name) {
			k.notBack = append(k.notBack, "the archive's "+p.Name+": this abox does not restore this part")
		}
	}
	k.part("Restarting agentd", "agentd restarted", "`sudo systemctl restart "+agentdUnit+"`", func() error {
		return sys.Systemctl(k.Ctx, k.S.Runner, "restart", agentdUnit)
	})

	for _, s := range k.back {
		k.info("came back: %s", s)
	}
	for _, s := range k.kept {
		k.info("kept: %s", s)
	}
	for _, s := range k.notBack {
		warnLine(k.Progress, k.S.Out, "did not come back: "+s)
	}
	if len(k.fails) > 0 {
		warnLine(k.Progress, k.S.Out, k.Paused())
		return fmt.Errorf("the restore did not finish: %s", strings.Join(k.fails, "; "))
	}
	return nil
}

var restoredParts = []string{"abox/admin", "abox/instance.json", "abox/catalog", "abox/skills", "abox/agentd", "credentials"}

func (k *BoxRestore) open(path string) (*backup.Archive, error) {
	a, err := backup.Open(path)
	if err != nil {
		return nil, err
	}
	switch m := a.Manifest; {
	case m.Kind != backup.KindBox:
		return nil, fmt.Errorf("%s is an extension's archive: `abox ext restore ID %s`", path, path)
	case newerRelease(m.Abox, buildinfo.Version):
		return nil, fmt.Errorf("%s was made by abox %s, newer than this %s: upgrade first", path, m.Abox, buildinfo.Version)
	case newerRelease(updatesFrom, m.Abox): // its tasks have a form that agentd does not read
		return nil, fmt.Errorf("%s was made by abox %s, and this release restores only a backup made by %s or later", path, m.Abox, updatesFrom)
	}
	return a, nil
}

func newerRelease(a, b string) bool {
	core, _, _ := strings.Cut(a, "-")
	var n [3]int
	if _, err := fmt.Sscanf(core, "%d.%d.%d", &n[0], &n[1], &n[2]); err != nil {
		return false
	}
	return VersionBefore(b, n[0], n[1], n[2])
}

// part restores one part as a step (running: its words while it runs; what: its line), a failure said and recorded.
func (k *BoxRestore) part(running, what, again string, fn func() error) {
	step(k.Progress, running, func() (bool, string) {
		return k.recorded(what, again, fn()), what
	})
}

// recorded records a failed part with what to run again once its cause is fixed; false when it failed.
func (k *BoxRestore) recorded(what, again string, err error) bool {
	if err != nil {
		fmt.Fprintf(k.S.Err, "abox: %s: %v\n", what, err)
		k.fails = append(k.fails, what+" (then "+again+")")
		return false
	}
	return true
}

func (k *BoxRestore) staged(name string) string {
	return filepath.Join(k.staging, filepath.FromSlash(name))
}

// credentials: only a missing one comes back, when a decrypt probe passes (never an older key over a rotated one).
func (k *BoxRestore) credentials(m backup.Manifest) error {
	store := &sys.Credstore{Ctx: k.Ctx, Runner: k.S.Runner, FS: k.S.FS, Getenv: k.S.Getenv, Paths: k.P, Err: k.S.Err, Root: k.B.Owners}
	var rows []box.RepoSecret
	if archived, err := box.LoadInstance(k.S.FS, k.staged("abox/instance.json")); err == nil {
		rows = archived.RepoSecrets
	}
	k.info("credentials")
	for _, c := range m.Credentials {
		file := k.staged("credentials/" + box.CredentialFile(c.Name))
		if store.Has(c.Name) {
			k.kept = append(k.kept, credentialWords(c)+": the one already here")
			continue
		}
		res, err := sys.RunProbe(k.Ctx, k.S.Runner, k.S.FS, sys.ProbeRequest{Credential: c.Name, File: file, Exec: []string{"true"},
			Stdout: io.Discard, Stderr: io.Discard})
		if err != nil || !res.OK() {
			k.notBack = append(k.notBack, credentialWords(c)+": it does not open on this box, set it again")
			continue
		}
		if err := store.Restore(c.Name, file); err != nil {
			return err
		}
		row := slices.IndexFunc(rows, func(r box.RepoSecret) bool { return r.Credential == c.Name })
		err = k.B.Record(func(in *box.Instance) error {
			if row >= 0 {
				in.SetRepoSecret(rows[row])
			}
			in.AddSecret(c.Name, store.File(c.Name), box.ProvenanceCreated)
			return nil
		})
		if err != nil {
			return err
		}
		k.back = append(k.back, credentialWords(c))
	}
	return nil
}

// admin replaces the admin's sources, the current ones kept in the ring; a linked folder is left alone.
func (k *BoxRestore) admin() error {
	src := k.staged("abox/admin")
	if !dirIn(k.S.FS, src) {
		return nil
	}
	k.info("the admin's configuration, prompts and admin files")
	uid, gid := -1, -1
	if info, err := k.S.FS.Stat(k.AdminHome); err == nil && k.B.Owners {
		uid, gid, _ = sys.FileOwner(info)
	}
	home, err := sys.OpenHome(k.AdminHome, uid, gid)
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	ring := filepath.Join(k.AdminHome, ".abox", "backups")
	stamp := k.now().Format("20060102T150405.000Z")
	if err := home.EnsureDir(ring, 0o700); err != nil {
		return err
	}
	if archived := filepath.Join(src, "config.json"); fileIn(k.S.FS, archived) {
		if err := k.adminConfig(home, archived, filepath.Join(ring, "config.json."+stamp), uid, gid); err != nil {
			return err
		}
	}
	dirs := []struct{ name, live string }{{"prompts", apply.PromptsSourceOf(k.AdminHome)}}
	for _, dir := range apply.AdminDirs(k.S.FS, k.P) {
		dirs = append(dirs, struct{ name, live string }{dir, filepath.Join(k.AdminHome, ".abox", dir)})
	}
	for _, d := range dirs {
		archived := filepath.Join(src, d.name)
		if !dirIn(k.S.FS, archived) {
			continue
		}
		info, err := home.Lstat(d.live)
		switch {
		case err == nil && info.Mode()&fs.ModeSymlink != 0:
			k.notBack = append(k.notBack, d.live+": a link, left alone (`tar -xzf ARCHIVE abox/admin/"+d.name+"` holds the archive's)")
			continue
		case err == nil:
			if err := home.Rename(d.live, filepath.Join(ring, d.name+"."+stamp)); err != nil {
				return err
			}
		case !errors.Is(err, fs.ErrNotExist):
			return err
		}
		if err := home.CopyIn(archived, d.live); err != nil {
			return err
		}
		k.back = append(k.back, d.live)
	}
	return nil
}

// adminConfig keeps the current configuration in the ring, then writes the archive's through a link the admin made.
func (k *BoxRestore) adminConfig(home *sys.Home, archived, kept string, uid, gid int) error {
	target := box.AdminConfigPath(k.AdminHome)
	if resolved, err := k.S.FS.Resolve(target); err == nil {
		target = resolved
	}
	data, err := k.S.FS.ReadFile(archived)
	if err != nil {
		return err
	}
	if current, err := k.S.FS.ReadFile(target); err == nil {
		if err := home.WriteFile(kept, current, 0o600); err != nil {
			return err
		}
	}
	if err := k.S.FS.WriteFileAs(target, data, 0o600, uid, gid); err != nil {
		return err
	}
	k.back = append(k.back, box.AdminConfigPath(k.AdminHome))
	return nil
}

// catalog puts back the outside extensions missing here, each with its consent (source.json).
func (k *BoxRestore) catalog() error {
	src, dest := k.staged("abox/catalog"), box.OutsideCatalog(k.P)
	entries, err := k.S.FS.ReadDir(src)
	if err != nil || dest == "" {
		return nil
	}
	k.info("the outside catalog")
	if err := k.B.EnsureRootDir(dest, box.OutsideCatalogMode); err != nil {
		return err
	}
	for _, e := range entries {
		to := filepath.Join(dest, e.Name())
		if _, err := k.S.FS.Lstat(to); err == nil {
			continue
		}
		if _, err := backup.CopyFiles(filepath.Join(src, e.Name()), to); err != nil {
			return err
		}
		k.back = append(k.back, "outside extension "+e.Name()+" in the catalog")
	}
	return nil
}

// skills puts the archive's skills back in the store as the admin's, as `abox skills add` does: the archive's replaces the
// box's of the same name, a copy kept in the box's backups. An extension's skill here, and the skills the archive lacks,
// stay as they are.
func (k *BoxRestore) skills() error {
	src := k.staged("abox/skills")
	entries, err := k.S.FS.ReadDir(src)
	if err != nil {
		return err
	}
	k.info("the admin's skills")
	archived, err := (&skills.Store{FS: k.S.FS, Manifest: filepath.Join(src, skillsRecords)}).Load()
	if err != nil {
		return err
	}
	store, err := skills.Open(k.S.FS, k.P, k.B.Agents(), k.B.Owners, k.now)
	if err != nil {
		return err
	}
	defer store.Close()
	store.Info = k.info
	here, err := store.Load()
	if err != nil {
		return err
	}
	var put []skills.Skill
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if id := skills.ExtensionOf(here.Skills[e.Name()].Owner); id != "" {
			k.notBack = append(k.notBack, "skill "+e.Name()+": extension "+id+" has a skill of that name here, left alone")
			continue
		}
		sk, err := skills.ReadDir(k.S.FS, filepath.Join(src, e.Name()))
		if err == nil {
			err = skills.Check(&sk)
		}
		if err != nil {
			k.notBack = append(k.notBack, render.Line(err.Error()))
			continue
		}
		put, names = append(put, sk), append(names, sk.Name)
	}
	kept, err := store.Backup(names)
	if err != nil {
		return err
	}
	if kept != "" {
		k.info("the replaced skills are kept in %s", kept)
	}
	for _, sk := range put {
		if err := store.Put(sk, skills.OwnerAdmin, archived.Skills[sk.Name].Source); err != nil {
			return err
		}
		k.back = append(k.back, "skill "+sk.Name)
	}
	return nil
}

func (k *BoxRestore) extension(id string) error {
	hooks := k.S
	hooks.Out = sys.DetailsOf(k.S.Out) // the hook's own lines are the details
	e := &engine.Extensions{Ctx: k.Ctx, S: hooks, P: k.P, B: k.B, Dir: apply.CatalogDir(k.P.Tree)}
	e.Cat, _ = apply.CatalogAt(k.S.FS, e.Dir, k.P)
	state, err := e.State()
	if err != nil {
		return err
	}
	m := e.Cat[id]
	if _, installed := state[id]; !installed || m == nil || m.Data == nil || m.Data.Restore == "" {
		k.notBack = append(k.notBack, "extension "+id+"'s data: not installed here with a data.restore hook (`abox ext restore "+id+" ARCHIVE` once it is)")
		return nil
	}
	k.info("restoring extension %s's data", id)
	before, err := e.ReplaceData(m, k.staged("ext/"+id), false)
	if before != "" {
		k.kept = append(k.kept, "extension "+id+"'s data from before the restore: "+before)
	}
	if err == nil {
		k.back = append(k.back, "extension "+id+"'s data")
	}
	return err
}

// agentd stages the daemon's state as the service account: agentd merges it at its next start.
func (k *BoxRestore) agentd() error {
	k.info("agentd's state")
	home, err := k.B.ServiceHome()
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	state := box.AgentdStateDir(k.P)
	dest := filepath.Join(state, "restore")
	if err := home.EnsureDir(state, box.WebReadDirMode); err != nil {
		return err
	}
	if err := home.RemoveAll(dest); err != nil {
		return err
	}
	if err := home.CopyIn(k.staged("abox/agentd"), dest); err != nil {
		return err
	}
	k.back = append(k.back, "agentd's state (merged at its start)")
	return nil
}
