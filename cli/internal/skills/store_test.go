package skills

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

func reviewSkill() Skill {
	return Skill{Name: "review", Files: map[string][]byte{"SKILL.md": []byte(goodSkill)}}
}

// Put reads the manifest before the disk changes and records the new skill even if the old copy stays (a warning).
func TestPutLoadsTheManifestFirstAndSavesItWhateverTheOldCopy(t *testing.T) {
	s, _, said := linkStore(t)
	if err := os.MkdirAll(filepath.Dir(s.Manifest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Manifest, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(reviewSkill(), OwnerAdmin, "here"); err == nil {
		t.Fatal("an unreadable manifest was overwritten")
	}
	if _, err := os.Lstat(filepath.Join(s.Dir, "review")); !os.IsNotExist(err) {
		t.Fatalf("the skill was written before the manifest was read: %v", err)
	}
	if err := os.Remove(s.Manifest); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(reviewSkill(), OwnerAdmin, "here"); err != nil {
		t.Fatal(err)
	}
	// the live copy holds a folder its removal cannot empty
	locked := filepath.Join(s.Dir, "review", "locked")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		entries, _ := os.ReadDir(s.Dir)
		for _, e := range entries {
			_ = os.Chmod(filepath.Join(s.Dir, e.Name(), "locked"), 0o755)
		}
	})
	next := reviewSkill()
	next.Files["notes.md"] = []byte("more\n")
	if err := s.Put(next, OwnerAdmin, "here"); err != nil {
		t.Fatalf("a leftover .old- copy failed the put: %v", err)
	}
	m, err := s.Load()
	if err != nil || len(m.Skills["review"].Files) != 2 {
		t.Fatalf("the manifest keeps the old hashes: %+v, %v", m.Skills["review"], err)
	}
	if !strings.Contains(strings.Join(*said, "\n"), ".old-") {
		t.Errorf("no warning about the leftover copy: %q", *said)
	}
}

// Drop reads the manifest first: an unreadable one leaves the skill on disk.
func TestDropLoadsTheManifestFirst(t *testing.T) {
	s, _, _ := linkStore(t)
	if err := s.Put(reviewSkill(), OwnerAdmin, "here"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Manifest, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Drop("review"); err == nil {
		t.Fatal("an unreadable manifest was not reported")
	}
	if _, err := os.Lstat(filepath.Join(s.Dir, "review")); err != nil {
		t.Fatalf("the skill went with its row left: %v", err)
	}
}

// Status's digest is the disk's, as skills sync reads it: a manifest record with no folder (a reinstall's leftover) is
// left out and named, a hand edit moves it, and an extension's skill is not the admin's.
func TestAdminDigestHashesTheDiskAndNamesARecordWithoutAFolder(t *testing.T) {
	s, _, _ := linkStore(t)
	p := box.Paths{StateDir: filepath.Dir(filepath.Dir(s.Manifest))}
	if got, missing := AdminDigest(sys.OSFS{}, p); got != (syncstate.Manifest{}).Digest() || missing != nil {
		t.Fatalf("no store yet: %q %q", got, missing)
	}
	if err := s.Put(reviewSkill(), OwnerAdmin, "here"); err != nil {
		t.Fatal(err)
	}
	plan := Skill{Name: "plan", Files: map[string][]byte{"SKILL.md": []byte(strings.Replace(goodSkill, "name: review", "name: plan", 1))}}
	if err := s.Put(plan, OwnerOf("docker"), "ext:docker"); err != nil {
		t.Fatal(err)
	}
	want := syncstate.Manifest{"review/SKILL.md": syncstate.Hash([]byte(goodSkill))}.Digest()
	if got, missing := AdminDigest(sys.OSFS{}, p); got != want || missing != nil {
		t.Fatalf("the admin's skill on disk: %q %q, want %q", got, missing, want)
	}
	m, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	m.Skills["gone"] = Record{Owner: OwnerAdmin, Source: "here", Files: syncstate.Manifest{"SKILL.md": "a hash"}}
	if err := s.save(m); err != nil {
		t.Fatal(err)
	}
	if got, missing := AdminDigest(sys.OSFS{}, p); got != want || !slices.Equal(missing, []string{"gone"}) {
		t.Fatalf("a record without its folder: %q %q", got, missing)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "review", "SKILL.md"), []byte(goodSkill+"\nedited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := AdminDigest(sys.OSFS{}, p); got == want || got == "" {
		t.Fatalf("a hand edit left the digest: %q", got)
	}
}

// A skill of the admin's that cannot be read leaves no digest: one without it would read as changed on the box.
func TestAdminDigestIsEmptyWithAnUnreadableSkill(t *testing.T) {
	s, _, _ := linkStore(t)
	if err := s.Put(reviewSkill(), OwnerAdmin, "here"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("SKILL.md", filepath.Join(s.Dir, "review", "link.md")); err != nil {
		t.Fatal(err)
	}
	p := box.Paths{StateDir: filepath.Dir(filepath.Dir(s.Manifest))}
	if got, missing := AdminDigest(sys.OSFS{}, p); got != "" || missing != nil {
		t.Errorf("%q %q", got, missing)
	}
}
