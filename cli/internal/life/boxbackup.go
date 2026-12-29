package life

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/skills"
	"github.com/taseenb/abox/cli/internal/sys"
)

const BoxArchive = backup.BoxPrefix

// skillsRecords: the records of the archive's abox/skills, beside the skills' folders (no skill's name has a dot).
const skillsRecords = "manifest.json"

// localCredential: a credential the box makes itself: never backed up.
func localCredential(cat ext.Catalog, name string) bool {
	if name == box.SecretsCAKey {
		return true
	}
	for _, m := range cat {
		if c, ok := m.Credentials[name]; ok && c.Generate != "" {
			return true
		}
	}
	return false
}

// BoxBackup is `abox backup`: one archive of abox's own data and of every subscribed extension's.
type BoxBackup struct {
	Ctx       context.Context
	S         sys.Session
	P         box.Paths
	B         *apply.Box
	AdminHome string
	// Out is the folder; "" is FinalBackups(P), which keeps the newest archive only.
	Out       string
	Skip      []string
	Scheduled bool
	// Progress shows a line per part (nil: none, the details say it all).
	Progress ArchiveProgress
}

// ArchiveProgress is the part of a command's progress (flow.Progress) a backup or a restore shows its parts with: a
// step's line (✓ or ✗) when it ends, a warning's (!).
type ArchiveProgress interface {
	Start(words string) (end func(ok bool, words string))
	Warn(words string)
}

// step runs fn as a step of p (fn alone without one): its words while it runs, said the line that stays ("" none).
func step(p ArchiveProgress, words string, fn func() (ok bool, said string)) bool {
	if p == nil {
		ok, _ := fn()
		return ok
	}
	end := p.Start(words)
	ok, said := fn()
	end(ok, said)
	return ok
}

// warnLine is a warning's line on p; without one, a detail.
func warnLine(p ArchiveProgress, details io.Writer, words string) {
	if p == nil {
		fmt.Fprintf(sys.DetailsOf(details), "   %s\n", words)
		return
	}
	p.Warn(words)
}

func (k *BoxBackup) info(format string, args ...any) {
	fmt.Fprintf(sys.DetailsOf(k.S.Out), "   "+format+"\n", args...)
}

func (k *BoxBackup) warn(format string, args ...any) {
	fmt.Fprintf(k.S.Err, "abox: warning: "+format+"\n", args...)
}

func (k *BoxBackup) now() time.Time {
	if k.S.Now != nil {
		return k.S.Now().UTC()
	}
	return time.Now().UTC()
}

// Run writes the archive and returns its path; "" when a scheduled run found the box busy. Each part is a line of
// Progress; the hooks' own lines are the details.
func (k *BoxBackup) Run() (string, error) {
	hooks := k.S
	hooks.Out = sys.DetailsOf(k.S.Out)
	e := &engine.Extensions{Ctx: k.Ctx, S: hooks, P: k.P, B: k.B, Dir: apply.CatalogDir(k.P.Tree)}
	e.Cat, _ = apply.CatalogAt(k.S.FS, e.Dir, k.P)
	subs, err := e.DataSubscribers()
	if err != nil {
		return "", err
	}
	for _, id := range k.Skip {
		if !slices.ContainsFunc(subs, func(m *ext.Manifest) bool { return m.ID == id }) {
			return "", fmt.Errorf("--skip %s: not an installed extension with a data.backup hook", id)
		}
	}
	wait := engine.ApplyLockWait
	if k.Scheduled {
		wait = 0
	}
	lock, err := sys.AcquireApplyLock(k.Ctx, k.P.Etc, k.S.Getenv, wait)
	if k.Scheduled && errors.Is(err, sys.ErrApplyBusy) {
		fmt.Fprintln(k.S.Out, "another abox is changing this box: no backup tonight")
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer lock.Release()

	dir := k.Out
	if dir == "" {
		dir = engine.FinalBackups(k.P)
	}
	if err := e.RootDirs(dir); err != nil {
		return "", err
	}
	if k.Out == "" {
		if err := k.B.EnsureRootDir(dir, 0o700); err != nil {
			return "", err
		}
	}
	if err := backup.Clean(dir); err != nil {
		return "", err
	}
	m := backup.Manifest{Abox: buildinfo.Version, Kind: backup.KindBox, Scheduled: k.Scheduled, Host: k.host()}
	var run []*ext.Manifest
	for _, s := range subs {
		switch {
		case slices.Contains(k.Skip, s.ID):
			m.LeftOut = append(m.LeftOut, backup.LeftOut{Ext: s.ID, Why: "--skip"})
		case k.Scheduled && !s.Data.Scheduled:
			m.LeftOut = append(m.LeftOut, backup.LeftOut{Ext: s.ID, Why: "not in the nightly backup"})
		default:
			run = append(run, s)
		}
	}
	if free, err := backup.Free(dir); err == nil {
		if need := k.estimate(run); free < need {
			return "", fmt.Errorf("%s has %s free and the backup needs about %s: --out DIR elsewhere, or --skip ID",
				dir, SizeOf(free), SizeOf(need))
		}
	}
	now := k.now()
	staging, err := backup.Staging(dir, now)
	if err != nil {
		return "", err
	}
	defer k.S.FS.RemoveAll(staging)

	var theirs []backup.Part
	for _, s := range run {
		part, empty := "ext/"+s.ID, false
		step(k.Progress, "Backing up extension "+s.ID+"'s data", func() (bool, string) {
			k.info("backing up extension %s's data", s.ID)
			var ok bool
			ok, err = e.BackupData(s, filepath.Join(staging, "ext", s.ID))
			switch {
			case err != nil:
				return false, "extension " + s.ID + "'s data"
			case !ok:
				empty = true
				return true, ""
			}
			return true, "extension " + s.ID + "'s data"
		})
		switch {
		case err != nil:
			return "", fmt.Errorf("could not back up extension %s's data (%v). Nothing was written. Add --skip %s to back up the rest", s.ID, err, s.ID)
		case empty:
			m.LeftOut = append(m.LeftOut, backup.LeftOut{Ext: s.ID, Why: "nothing to back up"})
			warnLine(k.Progress, k.S.Out, "extension "+s.ID+": no data to back up")
		default:
			theirs = append(theirs, backup.Part{Name: part, Ext: &backup.ExtRef{ID: s.ID, Version: s.Version}})
		}
	}
	var parts []backup.Part
	var creds []backup.Credential
	step(k.Progress, "Backing up abox's data", func() (bool, string) {
		k.info("backing up abox's data")
		parts, creds, err = k.aboxParts(staging, e.Cat)
		return err == nil, "abox's data"
	})
	if err != nil {
		return "", err
	}
	m.Parts, m.Credentials = append(parts, theirs...), creds
	m.CreatedAt = now.Format(time.RFC3339)
	dest := filepath.Join(dir, backup.Name(dir, BoxArchive, now))
	step(k.Progress, "Writing the archive", func() (bool, string) {
		if err = backup.Write(dest, staging, m); err != nil {
			return false, "the archive was not written"
		}
		return true, ""
	})
	if err != nil {
		return "", fmt.Errorf("cannot write %s: %w", dest, err)
	}
	if k.Out == "" {
		if err := backup.Prune(dir, BoxArchive, dest); err != nil {
			k.warn("could not delete the older archives in %s: %v", dir, err)
		}
	}
	for _, l := range m.LeftOut {
		k.info("left out: extension %s (%s)", l.Ext, l.Why)
	}
	return dest, nil
}

func (k *BoxBackup) adminPieces() []struct{ src, name string } {
	out := []struct{ src, name string }{
		{box.AdminConfigPath(k.AdminHome), "abox/admin/config.json"},
		{apply.PromptsSourceOf(k.AdminHome), "abox/admin/prompts"},
	}
	if dir := apply.AdminDirFor(k.S.FS, k.P, k.AdminHome); dir != "" {
		out = append(out, struct{ src, name string }{filepath.Join(k.AdminHome, ".abox", dir), "abox/admin/" + dir})
	}
	return out
}

func (k *BoxBackup) stateDir() string { return box.AgentdStateDir(k.P) }

func (k *BoxBackup) estimate(run []*ext.Manifest) int64 {
	paths := []string{k.P.Instance, k.P.Credstore, k.stateDir(), box.OutsideCatalog(k.P), box.SkillsStore(k.P)}
	for _, a := range k.adminPieces() {
		paths = append(paths, a.src)
	}
	for _, m := range run {
		for _, d := range m.DataDirs() {
			dir := filepath.Join(k.P.Root, d)
			if real, err := k.S.FS.Resolve(dir); err == nil {
				dir = real // an own service's state folder: /var/lib/ID is systemd's link to private/ID
			}
			paths = append(paths, dir)
		}
	}
	var n int64
	for _, p := range paths {
		if p != "" {
			n += backup.DiskSize(p)
		}
	}
	return n
}

func (k *BoxBackup) aboxParts(staging string, cat ext.Catalog) ([]backup.Part, []backup.Credential, error) {
	var parts []backup.Part
	at := func(name string) string { return filepath.Join(staging, filepath.FromSlash(name)) }
	admin := false
	for _, a := range k.adminPieces() {
		src, err := k.S.FS.Resolve(a.src) // the admin's own links (a dotfiles checkout)
		switch {
		case err != nil:
			continue
		case fileIn(k.S.FS, src):
			if err := backup.CopyFile(src, at(a.name)); err != nil {
				return nil, nil, err
			}
		case dirIn(k.S.FS, src):
			skipped, err := backup.CopyFiles(src, at(a.name))
			if err != nil {
				return nil, nil, err
			}
			k.leftOut(skipped)
		default:
			continue
		}
		admin = true
	}
	if admin {
		parts = append(parts, backup.Part{Name: "abox/admin"})
	}
	if fileIn(k.S.FS, k.P.Instance) {
		if err := backup.CopyFile(k.P.Instance, at("abox/instance.json")); err != nil {
			return nil, nil, err
		}
		parts = append(parts, backup.Part{Name: "abox/instance.json"})
	}
	if catalog := box.OutsideCatalog(k.P); catalog != "" && dirIn(k.S.FS, catalog) {
		skipped, err := backup.CopyFiles(catalog, at("abox/catalog"), ext.StagedDir)
		if err != nil {
			return nil, nil, err
		}
		k.leftOut(skipped)
		parts = append(parts, backup.Part{Name: "abox/catalog"})
	}
	for _, p := range []struct {
		name string
		copy func(string) (bool, error)
	}{{"abox/skills", k.skills}, {"abox/agentd", k.agentd}} {
		switch ok, err := p.copy(at(p.name)); {
		case err != nil:
			return nil, nil, err
		case ok:
			parts = append(parts, backup.Part{Name: p.name})
		}
	}
	creds, err := k.credentials(at("credentials"), cat)
	if err != nil {
		return nil, nil, err
	}
	if len(creds) > 0 {
		parts = append(parts, backup.Part{Name: "credentials"})
	}
	return parts, creds, nil
}

func (k *BoxBackup) leftOut(paths []string) {
	for _, p := range paths {
		k.warn("%s is not a regular file or a folder: left out", p)
	}
}

// skills copies the admin's skills, one folder each, beside a manifest.json of their records alone (an extension's come
// back with it). One that cannot be read is left out, said.
func (k *BoxBackup) skills(dest string) (bool, error) {
	all, m, unread, err := skills.ReadAdmin(k.S.FS, k.P)
	if err != nil {
		unread = append(unread, fmt.Errorf("the admin's skills: %w", err))
	}
	for _, err := range unread {
		k.warn("%v: left out", err)
	}
	records := map[string]skills.Record{}
	for name, files := range all {
		for _, rel := range slices.Sorted(maps.Keys(files)) {
			to := filepath.Join(dest, name, filepath.FromSlash(rel))
			if err := k.S.FS.EnsureDir(filepath.Dir(to), 0o700); err != nil {
				return false, err
			}
			if err := k.S.FS.WriteFile(to, files[rel], 0o600); err != nil {
				return false, err
			}
			records[name] = skills.Record{Owner: skills.OwnerAdmin, Source: m.Skills[name].Source, Files: skills.Hashes(files)}
		}
	}
	if len(records) == 0 {
		return false, nil
	}
	data, err := json.MarshalIndent(skills.Manifest{V: 1, Skills: records}, "", "  ")
	if err != nil {
		return false, err
	}
	return true, k.S.FS.WriteFile(filepath.Join(dest, skillsRecords), append(data, '\n'), 0o600)
}

// agentd copies the daemon's files through the service home: regular files only, no link followed. agentd keeps running,
// so a trail, a decision log or a handoff that it removed since the list is skipped: it is no longer the box's.
func (k *BoxBackup) agentd(dest string) (bool, error) {
	home, err := sys.OpenHome(k.P.Home, -1, -1)
	if err != nil {
		return false, nil
	}
	defer func() { _ = home.Close() }()
	src := k.stateDir()
	var files []string
	copied := 0
	for _, name := range []string{"state.json", "runs.jsonl"} {
		if info, err := home.Lstat(filepath.Join(src, name)); err == nil && info.Mode().IsRegular() {
			files = append(files, name)
		}
	}
	kept := len(files) // agentd never removes these
	files = append(files, filesUnder(home, src, "trails", 0)...)
	files = append(files, filesUnder(home, src, "decisions", 0)...)
	// a task's folder, and in it the folders of the thread's earlier tasks
	files = append(files, filesUnder(home, src, "handoffs", 2)...)
	for i, f := range files {
		to := filepath.Join(dest, filepath.FromSlash(f))
		if err := k.S.FS.EnsureDir(filepath.Dir(to), 0o700); err != nil {
			return false, err
		}
		from := filepath.Join(src, filepath.FromSlash(f))
		if err := home.CopyFileOut(from, to); err != nil {
			// asked of the source: the copy's own side missing is a failure
			if _, gone := home.Lstat(from); i >= kept && errors.Is(gone, fs.ErrNotExist) {
				continue
			}
			return false, fmt.Errorf("cannot copy %s: %w", filepath.Join(src, f), err)
		}
		copied++
	}
	return copied > 0, nil
}

// filesUnder lists the regular files of src's folder dir, and of its folders down to depth, relative to src.
func filesUnder(home *sys.Home, src, dir string, depth int) []string {
	var files []string
	entries, _ := home.ReadDir(filepath.Join(src, dir))
	for _, e := range entries {
		rel := dir + "/" + e.Name()
		switch {
		case e.Type().IsRegular() && !strings.HasSuffix(rel, ".tmp"): // a write in progress
			files = append(files, rel)
		case e.IsDir() && depth > 0:
			files = append(files, filesUnder(home, src, rel, depth-1)...)
		}
	}
	return files
}

// credentials copies the sealed files the instance record names, as they are, and says what each one is.
func (k *BoxBackup) credentials(dest string, cat ext.Catalog) ([]backup.Credential, error) {
	in, err := box.LoadInstance(k.S.FS, k.P.Instance)
	if err != nil {
		return nil, err
	}
	repo := map[string]string{}
	for _, r := range in.RepoSecrets {
		if r.Credential != "" {
			repo[r.Credential] = r.Repo + " " + r.Name
		}
	}
	store := &sys.Credstore{FS: k.S.FS, Paths: k.P}
	var out []backup.Credential
	for _, name := range in.SealedNames() {
		if localCredential(cat, name) || slices.ContainsFunc(out, func(c backup.Credential) bool { return c.Name == name }) {
			continue
		}
		src := store.File(name)
		if !fileIn(k.S.FS, src) {
			k.warn("credential %s is recorded but %s is missing: left out", name, src)
			continue
		}
		if err := backup.CopyFile(src, filepath.Join(dest, filepath.Base(src))); err != nil {
			return nil, err
		}
		out = append(out, backup.Credential{Name: name, Meaning: meaning(name, repo, cat)})
	}
	return out, nil
}

func meaning(name string, repo map[string]string, cat ext.Catalog) string {
	switch {
	case strings.HasPrefix(name, "provider_"):
		return "provider " + strings.TrimPrefix(name, "provider_") + "'s API key"
	case repo[name] != "":
		return "repository secret " + repo[name]
	}
	for _, id := range cat.IDs() {
		if _, ok := cat[id].Credentials[name]; ok {
			return "extension " + id + "'s credential"
		}
	}
	return ""
}

func (k *BoxBackup) host() backup.Host {
	data, _ := k.S.FS.ReadFile(k.P.Instance)
	h := backup.Host{}
	if in, err := box.ReadInstance(data); err == nil {
		h.InstallID = in.InstallID
		if in.Secrets.Key != nil {
			h.KeyMode = *in.Secrets.Key
		}
	}
	id, _ := k.S.FS.ReadFile(filepath.Join(k.P.Root, "/etc/machine-id"))
	h.MachineID = strings.TrimSpace(string(id))
	return h
}

// SizeOf is n bytes in words: "12 KiB", "3.4 MiB", "1.2 GiB".
func SizeOf(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KiB", (n+1023)/1024)
}
