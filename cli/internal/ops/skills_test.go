package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/skills"
)

const reviewSkill = "---\nname: review\ndescription: Review a change before it is pushed.\n---\n\n# review\n"

func skillsWorld(t *testing.T) (Deps, string) {
	t.Helper()
	d, _ := world(t)
	home := box.AgentAccountOf(d.P, d.S.Getenv, nil).Home
	if err := os.MkdirAll(home, 0o750); err != nil {
		t.Fatal(err)
	}
	return d, box.SkillsStore(d.P)
}

func putReview(t *testing.T, d Deps, text string) *SkillsWritten {
	t.Helper()
	res, err := Do(context.Background(), d, Must("skills.write"), SkillsWriteArgs{Put: []SkillPut{{Name: "review", Source: "local",
		Files: map[string][]byte{"SKILL.md": []byte(text), "refs/notes.md": []byte("notes\n")}}}})
	if err != nil {
		t.Fatal(err)
	}
	return res.(*SkillsWritten)
}

// A write leaves folders 0755 and files 0644: the agents read the store, never write it.
func TestSkillsWriteLeavesTheStoreReadOnlyToTheAgents(t *testing.T) {
	t.Parallel()
	d, dir := skillsWorld(t)
	putReview(t, d, reviewSkill)
	root := os.Geteuid() == 0
	err := filepath.Walk(filepath.Dir(dir), func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		want := os.FileMode(0o644)
		if info.IsDir() {
			want = 0o755
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s is %04o, not %04o", p, info.Mode().Perm(), want)
		}
		if st, ok := info.Sys().(*syscall.Stat_t); root && ok && (st.Uid != 0 || st.Gid != 0) {
			t.Errorf("%s is not root's", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "review", "refs", "notes.md")); string(data) != "notes\n" {
		t.Fatalf("the skill's file: %q", data)
	}
	res, err := Do(context.Background(), d, Must("skills.state"), SkillsStateArgs{})
	if err != nil {
		t.Fatal(err)
	}
	st := res.(*SkillsState)
	if len(st.Skills) != 1 || st.Skills[0].Owner != skills.OwnerAdmin || st.Skills[0].Source != "local" || !st.Skills[0].InSync ||
		st.Skills[0].Description == "" || st.Skills[0].Content != nil {
		t.Fatalf("the state: %+v", st.Skills)
	}
}

// The mode check refuses a store an agent could write: a group- or world-writable file or folder, a link.
func TestTheModeCheckRefusesWhatTheAgentsCouldWrite(t *testing.T) {
	t.Parallel()
	d, dir := skillsWorld(t)
	putReview(t, d, reviewSkill)
	s, err := skills.Open(d.S.FS, d.P, box.AgentAccountOf(d.P, d.S.Getenv, nil), false, d.S.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Verify(filepath.Join(dir, "review")); err != nil {
		t.Fatalf("a clean skill: %v", err)
	}
	for _, c := range []struct {
		name string
		mess func() error
	}{
		{"a file 0664", func() error { return os.Chmod(filepath.Join(dir, "review", "SKILL.md"), 0o664) }},
		{"a folder 0777", func() error { return os.Chmod(filepath.Join(dir, "review", "refs"), 0o777) }},
		{"a link", func() error { return os.Symlink("/etc/passwd", filepath.Join(dir, "review", "passwd")) }},
	} {
		putReview(t, d, reviewSkill)
		if err := c.mess(); err != nil {
			t.Fatal(err)
		}
		if err := s.Verify(filepath.Join(dir, "review")); err == nil {
			t.Errorf("%s passes the mode check", c.name)
		}
	}
}

func TestSkillsWriteRefusesAnInvalidSkillAndAnExtensionsOne(t *testing.T) {
	t.Parallel()
	d, dir := skillsWorld(t)
	_, err := Do(context.Background(), d, Must("skills.write"), SkillsWriteArgs{Put: []SkillPut{{Name: "review",
		Files: map[string][]byte{"SKILL.md": []byte(reviewSkill), "../out": []byte("x")}}}})
	if KindOf(err) != KindRefused {
		t.Fatalf("a path out of the folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "review")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused skill was written")
	}
	s, err := skills.Open(d.S.FS, d.P, box.AgentAccountOf(d.P, d.S.Getenv, nil), false, d.S.Now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Put(skills.Skill{Name: "review", Files: map[string][]byte{"SKILL.md": []byte(reviewSkill)}}, skills.OwnerOf("docker"), "ext:docker"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	for _, args := range []SkillsWriteArgs{{Remove: []string{"review"}},
		{Put: []SkillPut{{Name: "review", Files: map[string][]byte{"SKILL.md": []byte(reviewSkill)}}}}} {
		_, err := Do(context.Background(), d, Must("skills.write"), args)
		if KindOf(err) != KindRefused || !strings.Contains(err.Error(), "docker") {
			t.Fatalf("an extension's skill: %v", err)
		}
	}
}

// What a write replaces is kept in /var/backups/abox/skills-STAMP/ first.
func TestSkillsWriteBacksUpWhatItReplaces(t *testing.T) {
	t.Parallel()
	d, _ := skillsWorld(t)
	if res := putReview(t, d, reviewSkill); res.Backup != "" {
		t.Fatalf("nothing to back up the first time: %s", res.Backup)
	}
	res := putReview(t, d, strings.Replace(reviewSkill, "# review", "# review v2", 1))
	if !strings.HasPrefix(res.Backup, filepath.Join(box.BackupsDir(d.P), "skills-")) {
		t.Fatalf("the backup: %q", res.Backup)
	}
	if data, _ := os.ReadFile(filepath.Join(res.Backup, "review", "SKILL.md")); string(data) != reviewSkill {
		t.Fatalf("the backup holds %q", data)
	}
	st, _ := Do(context.Background(), d, Must("skills.state"), SkillsStateArgs{Files: true})
	before := st.(*SkillsState).Digest
	if string(st.(*SkillsState).Skills[0].Content["SKILL.md"]) == reviewSkill {
		t.Fatal("the state's content is the new one")
	}
	_, err := Do(context.Background(), d, Must("skills.write"), SkillsWriteArgs{Remove: []string{"review"}, Digest: "stale"})
	if KindOf(err) != KindConflict {
		t.Fatalf("a stale digest: %v", err)
	}
	if _, err := Do(context.Background(), d, Must("skills.write"), SkillsWriteArgs{Remove: []string{"review"}, Digest: before}); err != nil {
		t.Fatal(err)
	}
}

// A manifest record with no folder on the box (a reinstall's leftover) is removed like any of the admin's skills: the
// remove drops its row, with nothing to back up.
func TestSkillsWriteRemovesARecordWithoutAFolder(t *testing.T) {
	t.Parallel()
	d, dir := skillsWorld(t)
	putReview(t, d, reviewSkill)
	if err := os.RemoveAll(filepath.Join(dir, "review")); err != nil {
		t.Fatal(err)
	}
	res, err := Do(context.Background(), d, Must("skills.state"), SkillsStateArgs{})
	if err != nil {
		t.Fatal(err)
	}
	st := res.(*SkillsState)
	if len(st.Skills) != 1 || st.Skills[0].Owner != skills.OwnerAdmin || len(st.Skills[0].Files) != 0 || st.Skills[0].InSync {
		t.Fatalf("the record without its folder: %+v", st.Skills)
	}
	out, err := Do(context.Background(), d, Must("skills.write"), SkillsWriteArgs{Remove: []string{"review"}, Digest: st.Digest})
	if err != nil {
		t.Fatal(err)
	}
	if w := out.(*SkillsWritten); w.Backup != "" || !slices.Equal(w.Removed, []string{"review"}) {
		t.Fatalf("the remove: %+v", w)
	}
	res, _ = Do(context.Background(), d, Must("skills.state"), SkillsStateArgs{})
	if left := res.(*SkillsState).Skills; len(left) != 0 {
		t.Fatalf("the record stays: %+v", left)
	}
}
