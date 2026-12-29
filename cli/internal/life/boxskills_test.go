package life

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/skills"
)

func (w *backupWorld) store() *skills.Store {
	w.t.Helper()
	s, b := w.session()
	st, err := skills.Open(s.FS, w.p, b.Agents(), b.Owners, b.S.Now)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(st.Close)
	return st
}

// skill puts a skill of owner in the world's store, its notes the text given.
func (w *backupWorld) skill(name, owner, source, notes string) {
	w.t.Helper()
	sk := skills.Skill{Name: name, Files: map[string][]byte{
		"SKILL.md": []byte("---\nname: " + name + "\ndescription: A test.\n---\n"), "docs/notes.md": []byte(notes)}}
	if err := w.store().Put(sk, owner, source); err != nil {
		w.t.Fatal(err)
	}
}

// skillsWorld is restoreWorld with the admin's skills plan, review and taken, and the extension ext-a's skill own, in
// its archive.
func skillsWorld(t *testing.T) (*backupWorld, string) {
	w, _ := restoreWorld(t)
	for _, name := range []string{"plan", "review", "taken"} {
		w.skill(name, skills.OwnerAdmin, "https://example.com/s#"+name+"@abc", "archived")
	}
	w.skill("own", skills.OwnerOf("ext-a"), "extension ext-a", "archived")
	dest, err := w.backup(filepath.Join(w.root, "out"), true)
	if err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	return w, dest
}

// The archive holds the admin's skills with their records, never an extension's; one that cannot be read is left out,
// said, and the others stay in.
func TestABoxBackupHoldsTheAdminsSkills(t *testing.T) {
	w, dest := skillsWorld(t)
	m, dir := w.open(dest)
	if _, ok := m.Part("abox/skills"); !ok {
		t.Fatalf("parts: %s", partNames(m))
	}
	if got := w.read(filepath.Join(dir, "abox/skills/review/docs/notes.md")); got != "archived" {
		t.Errorf("review's notes: %q", got)
	}
	records := w.read(filepath.Join(dir, "abox/skills/manifest.json"))
	if _, err := os.Lstat(filepath.Join(dir, "abox/skills/own")); err == nil || strings.Contains(records, `"own"`) ||
		!strings.Contains(records, "https://example.com/s#review@abc") {
		t.Errorf("own in the archive (%v), or the records:\n%s", err, records)
	}

	if err := os.Symlink("/etc/passwd", filepath.Join(w.store().Dir, "review", "link")); err != nil {
		t.Fatal(err)
	}
	dest, err := w.backup(filepath.Join(w.root, "out2"), false)
	if err != nil {
		t.Fatal(err)
	}
	_, dir = w.open(dest)
	if _, err := os.Lstat(filepath.Join(dir, "abox/skills/review")); err == nil || w.read(filepath.Join(dir, "abox/skills/plan/docs/notes.md")) != "archived" ||
		!strings.Contains(w.err.String(), "abox: warning: skill review: ") || !strings.Contains(w.err.String(), "link is not a plain file: left out\n") {
		t.Errorf("review %v, stderr %q", err, w.err.String())
	}
}

// A restore puts the admin's skills back with their sources: over the box's own of the same name (a copy kept), never
// over an extension's; a skill the archive lacks stays.
func TestABoxRestorePutsTheAdminsSkillsBack(t *testing.T) {
	w, dest := skillsWorld(t)
	st := w.store()
	for _, name := range []string{"plan", "review", "taken"} {
		if err := st.Drop(name); err != nil {
			t.Fatal(err)
		}
	}
	w.skill("review", skills.OwnerAdmin, "here", "newer")
	w.skill("later", skills.OwnerAdmin, "here", "newer")
	w.skill("taken", skills.OwnerOf("ext-b"), "extension ext-b", "ext-b's")
	if err := w.restore(dest, false, nil); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	for name, want := range map[string]string{"plan": "archived", "review": "archived", "later": "newer", "taken": "ext-b's"} {
		if got := w.read(filepath.Join(st.Dir, name, "docs/notes.md")); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	m, err := st.Load()
	if err != nil || m.Skills["plan"].Owner != skills.OwnerAdmin || m.Skills["plan"].Source != "https://example.com/s#plan@abc" ||
		m.Skills["taken"].Owner != skills.OwnerOf("ext-b") {
		t.Errorf("%v, records %+v", err, m.Skills)
	}
	kept, _ := filepath.Glob(filepath.Join(st.Backups, "skills-*"))
	if len(kept) != 1 || w.read(filepath.Join(kept[0], "review/docs/notes.md")) != "newer" {
		t.Fatalf("the replaced skill's copy: %q", kept)
	}
	out := w.out.String()
	for _, line := range []string{"   the admin's skills\n", "   the replaced skills are kept in " + kept[0] + "\n", "   came back: skill plan\n", "   came back: skill review\n",
		"   did not come back: skill taken: extension ext-b has a skill of that name here, left alone\n"} {
		if !strings.Contains(out, line) {
			t.Errorf("no %q in:\n%s", line, out)
		}
	}
	if strings.Index(out, "(applied)") > strings.Index(out, "   the admin's skills\n") {
		t.Errorf("the skills came before config sync:\n%s", out)
	}
}

// A store that cannot take the skills fails that part alone, with the command to run again.
func TestARestoreThatCannotPutTheSkillsGoesOn(t *testing.T) {
	w, dest := skillsWorld(t)
	w.write(w.store().Manifest, "not json")
	err := w.restore(dest, false, nil)
	if err == nil || err.Error() != "the restore did not finish: the admin's skills (then `sudo abox restore "+dest+"`)" ||
		!strings.Contains(w.out.String(), "came back: agentd's state") {
		t.Errorf("%v\n%s", err, w.out.String())
	}
}

// A box with no skill of the admin's makes no part.
func TestABackupWithoutSkillsHasNoPart(t *testing.T) {
	w := newBackupWorld(t)
	w.skill("own", skills.OwnerOf("ext-a"), "extension ext-a", "x")
	dest, err := w.backup("", false)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := w.open(dest)
	if slices.ContainsFunc(m.Parts, func(p backup.Part) bool { return p.Name == "abox/skills" }) {
		t.Errorf("parts: %s", partNames(m))
	}
}

// A skill of the archive that `abox skills add` would refuse is not put in the store, said; the others come back.
func TestABoxRestoreChecksTheArchivesSkills(t *testing.T) {
	w, _ := skillsWorld(t)
	st := w.store()
	w.skill("odd", skills.OwnerAdmin, "here", "x")
	if err := os.Remove(filepath.Join(st.Dir, "odd", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	dest, err := w.backup(filepath.Join(w.root, "out3"), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(st.Dir, "odd")); err != nil {
		t.Fatal(err)
	}
	if err := w.restore(dest, false, nil); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	if _, err := os.Lstat(filepath.Join(st.Dir, "odd")); err == nil ||
		!strings.Contains(w.out.String(), "did not come back: skill odd has no SKILL.md\n") || !strings.Contains(w.out.String(), "came back: skill plan\n") {
		t.Errorf("odd in the store (%v), or not said:\n%s", err, w.out.String())
	}
}
