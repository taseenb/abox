package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// ExtBackup is `abox ext backup ID`: the data in a one-part archive ID-STAMP.tar.gz in out (default
// /var/backups/abox/ID); "" when there was nothing to back up.
func (e *Extensions) ExtBackup(id, out string) (string, error) {
	subs, err := e.DataSubscribers()
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(subs, func(m *ext.Manifest) bool { return m.ID == id })
	if i < 0 {
		return "", fmt.Errorf("%s is not an installed extension with a data.backup hook", id)
	}
	lock, err := sys.AcquireApplyLock(e.Ctx, e.P.Etc, e.S.Getenv, ApplyLockWait)
	if err != nil {
		return "", err
	}
	defer lock.Release()
	if out == "" {
		out = filepath.Join(FinalBackups(e.P), id)
	}
	return e.ExtensionArchive(subs[i], out, id)
}

// beforeRestore: the prefix of the archive that a restore makes of the data it replaces.
const beforeRestore = "before-restore"

// OwnArchives is every archive in an extension's own folder, newest first: ext backup's, the final one of a removal, and
// those of the data that a restore replaced.
func OwnArchives(dir, id string) []string { return backup.ArchivesOf(dir, id, "final", beforeRestore) }

// ExtArchives is what ExtRestore may take for id, newest first by the time each was made: the whole-box archives that
// hold its part and its own in /var/backups/abox/ID.
func (e *Extensions) ExtArchives(id string) []string {
	var out []string
	for _, a := range backup.Archives(FinalBackups(e.P), backup.BoxPrefix) {
		if m, err := backup.Peek(a); err == nil && slices.ContainsFunc(m.Parts, func(p backup.Part) bool { return p.Name == "ext/"+id }) {
			out = append(out, a)
		}
	}
	return backup.NewestFirst(append(out, OwnArchives(filepath.Join(FinalBackups(e.P), id), id)...))
}

// Restored: the archive or folder the data came from, and the archive of what they replaced, "" when there is none.
type Restored struct{ From, Before string }

// ReplaceData is a person's restore of m's data from src. The data that are there go first into an archive of their own,
// whose path it returns, also with a later error: "" when there was nothing, or with noBackup. Without that archive
// nothing is restored. An empty src is refused before anything runs.
func (e *Extensions) ReplaceData(m *ext.Manifest, src string, noBackup bool) (before string, err error) {
	if e.emptyDir(src) {
		return "", fmt.Errorf("it holds no data of %s, so there is nothing to restore", m.ID)
	}
	if !noBackup && m.Data.Backup != "" {
		if before, err = e.ExtensionArchive(m, filepath.Join(FinalBackups(e.P), m.ID), beforeRestore); err != nil {
			return "", fmt.Errorf("could not back up the data that %s has now, so nothing was restored: %w. "+
				"To restore without that backup, run sudo abox ext restore --no-backup %s ARCHIVE", m.ID, err, m.ID)
		}
	}
	if _, err := e.RestoreData(m, src); err != nil {
		if before != "" {
			err = fmt.Errorf("%w. The data from before the restore are in %s", err, before)
		}
		return before, err
	}
	return before, nil
}

// ExtRestore is `abox ext restore ID [ARCHIVE|DIR]`: a folder goes to the hook as is; no argument takes the newest
// archive holding ID that is no restore's own, so the same command again restores the same data.
func (e *Extensions) ExtRestore(id, from string, noBackup bool) (Restored, error) {
	none := Restored{}
	state, err := e.State()
	if err != nil {
		return none, err
	}
	m := e.Cat[id]
	if _, installed := state[id]; !installed || m == nil || m.Data == nil || m.Data.Restore == "" {
		return none, fmt.Errorf("%s is not an installed extension with a data.restore hook", id)
	}
	part := "ext/" + id
	if from == "" {
		archives := slices.DeleteFunc(e.ExtArchives(id), func(a string) bool { return strings.HasPrefix(filepath.Base(a), beforeRestore+"-") })
		if len(archives) == 0 {
			return none, fmt.Errorf("no archive holds the data of %s. Name an archive or a folder", id)
		}
		from = archives[0]
	}
	lock, err := sys.AcquireApplyLock(e.Ctx, e.P.Etc, e.S.Getenv, ApplyLockWait)
	if err != nil {
		return none, err
	}
	defer lock.Release()
	src := from
	if !dirIn(e.S.FS, from) {
		a, err := backup.Open(from)
		if err != nil {
			return none, err
		}
		if _, ok := a.Manifest.Part(part); !ok {
			return none, fmt.Errorf("%s holds no %s", from, part)
		}
		dir := FinalBackups(e.P)
		if err := e.RootDirs(dir); err != nil {
			return none, err
		}
		if err := e.B.EnsureRootDir(dir, 0o700); err != nil {
			return none, err
		}
		staging, err := backup.Staging(dir, e.S.Now())
		if err != nil {
			return none, err
		}
		defer e.S.FS.RemoveAll(staging)
		if err := a.Extract(staging, part); err != nil {
			return none, err
		}
		src = filepath.Join(staging, filepath.FromSlash(part))
	}
	before, err := e.ReplaceData(m, src, noBackup)
	if err != nil {
		return none, fmt.Errorf("%s: %w", from, err)
	}
	return Restored{From: from, Before: before}, nil
}
