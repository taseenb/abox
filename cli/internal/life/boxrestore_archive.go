package life

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The archive a restore names: the one checked (Open), what it holds (Tell), what a restore of it changes (Changes),
// and the archives a terminal chooses among (BoxArchives).

// Open checks the archive (its checksum, a whole-box archive this abox reads) as a step: the archive Run restores.
func (k *BoxRestore) Open() (*backup.Archive, error) {
	if k.opened != nil {
		return k.opened, nil
	}
	path := k.Archive
	if path == "" {
		if path = backup.Newest(engine.FinalBackups(k.P), BoxArchive); path == "" {
			return nil, fmt.Errorf("no archive in %s: name one", engine.FinalBackups(k.P))
		}
	}
	var err error
	step(k.Progress, "Checking the archive", func() (bool, string) {
		k.opened, err = k.open(path)
		if err != nil {
			return false, "the archive did not check"
		}
		return true, "archive checked: " + path
	})
	return k.opened, err
}

// Tell writes what the archive holds: who made it and when, its parts, what is not in it, its credentials (the
// archive's words made safe for a terminal: it may come from another box).
func (k *BoxRestore) Tell(w io.Writer, a *backup.Archive) {
	k.told = true
	m := a.Manifest
	from := "another box"
	if live := (&BoxBackup{S: k.S, P: k.P}).host(); m.Host.InstallID != "" && m.Host.InstallID == live.InstallID {
		from = "this box"
	}
	made := "made by abox " + m.Abox + " at " + stampWords(m.CreatedAt)
	if m.Scheduled {
		made += " (nightly)"
	}
	made += ", from " + from
	if info, err := k.S.FS.Stat(a.Path); err == nil {
		made += ", " + SizeOf(info.Size())
	}
	fmt.Fprintf(w, "  %s\n", render.Line(made))
	var parts []string
	for _, p := range m.Parts {
		parts = append(parts, p.Name)
	}
	fmt.Fprintf(w, "  parts: %s\n", render.Line(strings.Join(parts, " ")))
	for _, l := range m.LeftOut {
		fmt.Fprintf(w, "  not in it: extension %s (%s)\n", render.Line(l.Ext), render.Line(l.Why))
	}
	for _, c := range m.Credentials {
		fmt.Fprintf(w, "  credential: %s\n", render.Line(credentialWords(c)))
	}
}

// Changes says what a restore replaces and what it keeps, for the question before it.
func (k *BoxRestore) Changes(w io.Writer) {
	fmt.Fprintf(w, "Restoring replaces the admin's configuration, prompts and admin files (the current ones are kept\n"+
		"in %s), the admin's skills of the same name (kept in %s)\n"+
		"and each extension's data; the credentials already here stay.\n", filepath.Join(k.AdminHome, ".abox", "backups"), box.BackupsDir(k.P))
}

// stampWords: an archive's RFC 3339 time as "2026-11-21 03:30 UTC" (as it is when it does not read).
func stampWords(stamp string) string {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return stamp
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

// BoxArchiveFile is a whole-box archive a restore can name: its path, size and manifest (read, not checked: Open checks).
type BoxArchiveFile struct {
	Path     string
	Size     int64
	Manifest backup.Manifest
}

// Note: the archive in a choice's words: when, by which abox, how big.
func (f BoxArchiveFile) Note() string {
	words := stampWords(f.Manifest.CreatedAt) + " · abox " + f.Manifest.Abox + " · " + SizeOf(f.Size)
	if f.Manifest.Scheduled {
		words += " · nightly"
	}
	return words
}

// BoxArchives: the whole-box archives a restore can name, newest first: abox-*.tar.gz in FinalBackups(p) and in the
// admin's home.
func BoxArchives(s sys.Session, p box.Paths, adminHome string) []BoxArchiveFile {
	var out []BoxArchiveFile
	for _, dir := range []string{engine.FinalBackups(p), adminHome} {
		if dir == "" {
			continue
		}
		for _, path := range backup.Archives(dir, BoxArchive) {
			m, err := backup.Peek(path)
			if err != nil || m.Kind != backup.KindBox {
				continue
			}
			f := BoxArchiveFile{Path: path, Manifest: m}
			if info, err := s.FS.Stat(path); err == nil {
				f.Size = info.Size()
			}
			out = append(out, f)
		}
	}
	slices.SortStableFunc(out, func(a, b BoxArchiveFile) int { return strings.Compare(b.Manifest.CreatedAt, a.Manifest.CreatedAt) })
	return out
}

func credentialWords(c backup.Credential) string {
	if c.Meaning == "" {
		return c.Name
	}
	return c.Meaning + " (" + c.Name + ")"
}
