package engine

import (
	"fmt"
	"path/filepath"
	"slices"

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

// ExtArchives is what ExtRestore may take for id with none named, newest first by the time each was made: the whole-box
// archives that hold its part and its own in /var/backups/abox/ID (its final one among them).
func (e *Extensions) ExtArchives(id string) []string {
	var out []string
	for _, a := range backup.Archives(FinalBackups(e.P), backup.BoxPrefix) {
		if m, err := backup.Peek(a); err == nil && slices.ContainsFunc(m.Parts, func(p backup.Part) bool { return p.Name == "ext/"+id }) {
			out = append(out, a)
		}
	}
	return backup.NewestFirst(append(out, backup.ArchivesOf(filepath.Join(FinalBackups(e.P), id), id, "final")...))
}

// ExtRestore is `abox ext restore ID [ARCHIVE|DIR]`: a folder goes to the hook as is; no argument takes the newest
// archive holding ID (ExtArchives' first).
func (e *Extensions) ExtRestore(id, from string) (string, error) {
	state, err := e.State()
	if err != nil {
		return "", err
	}
	m := e.Cat[id]
	if _, installed := state[id]; !installed || m == nil || m.Data == nil || m.Data.Restore == "" {
		return "", fmt.Errorf("%s is not an installed extension with a data.restore hook", id)
	}
	part := "ext/" + id
	if from == "" {
		archives := e.ExtArchives(id)
		if len(archives) == 0 {
			return "", fmt.Errorf("no archive holds the data of %s. Name an archive or a folder", id)
		}
		from = archives[0]
	}
	lock, err := sys.AcquireApplyLock(e.Ctx, e.P.Etc, e.S.Getenv, ApplyLockWait)
	if err != nil {
		return "", err
	}
	defer lock.Release()
	if dirIn(e.S.FS, from) {
		_, err := e.RestoreData(m, from)
		return from, err
	}
	a, err := backup.Open(from)
	if err != nil {
		return "", err
	}
	if _, ok := a.Manifest.Part(part); !ok {
		return "", fmt.Errorf("%s holds no %s", from, part)
	}
	dir := FinalBackups(e.P)
	if err := e.RootDirs(dir); err != nil {
		return "", err
	}
	if err := e.B.EnsureRootDir(dir, 0o700); err != nil {
		return "", err
	}
	staging, err := backup.Staging(dir, e.S.Now())
	if err != nil {
		return "", err
	}
	defer e.S.FS.RemoveAll(staging)
	if err := a.Extract(staging, part); err != nil {
		return "", err
	}
	switch ok, err := e.RestoreData(m, filepath.Join(staging, filepath.FromSlash(part))); {
	case err != nil:
		return "", err
	case !ok:
		return "", fmt.Errorf("the data of %s in %s are empty, so there is nothing to restore", id, from)
	}
	return from, nil
}
