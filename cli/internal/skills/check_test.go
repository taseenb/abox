package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

const goodSkill = "---\nname: review\ndescription: Review a change before it is pushed.\n---\n\n# review\n"

func writeSkill(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, text := range files {
		file := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAValidSkillIsReadWithoutItsExecutableBit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "review")
	writeSkill(t, dir, map[string]string{"SKILL.md": goodSkill, "scripts/run.sh": "echo hi\n"})
	sk, err := ReadDir(sys.OSFS{NoSync: true}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if sk.Name != "review" || len(sk.Files) != 2 || string(sk.Files["scripts/run.sh"]) != "echo hi\n" {
		t.Fatalf("read %+v", sk)
	}
	if err := Check(&sk); err != nil {
		t.Fatal(err)
	}
	if sk.Description != "Review a change before it is pushed." {
		t.Fatalf("description %q", sk.Description)
	}
}

func TestTheCheckRefuses(t *testing.T) {
	fsys := sys.OSFS{NoSync: true}
	t.Run("a symbolic link", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "review")
		writeSkill(t, dir, map[string]string{"SKILL.md": goodSkill})
		if err := os.Symlink("/etc/passwd", filepath.Join(dir, "passwd")); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadDir(fsys, dir); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Fatalf("a link: %v", err)
		}
	})
	t.Run("a name that is not the folder's", func(t *testing.T) {
		err := Check(&Skill{Name: "other", Files: map[string][]byte{"SKILL.md": []byte(goodSkill)}})
		if err == nil || !strings.Contains(err.Error(), "name") {
			t.Fatalf("a name mismatch: %v", err)
		}
	})
	t.Run("1 MiB and one byte", func(t *testing.T) {
		big := make([]byte, MaxBytes+1-len(goodSkill))
		err := Check(&Skill{Name: "review", Files: map[string][]byte{"SKILL.md": []byte(goodSkill), "big.txt": big}})
		if err == nil || !strings.Contains(err.Error(), "MiB") {
			t.Fatalf("too large: %v", err)
		}
		ok := Check(&Skill{Name: "review", Files: map[string][]byte{"SKILL.md": []byte(goodSkill), "big.txt": big[1:]}})
		if ok != nil {
			t.Fatalf("1 MiB exactly is allowed: %v", ok)
		}
	})
	t.Run("a path out of the folder", func(t *testing.T) {
		for _, rel := range []string{"../x", "a/../../x", "/etc/x", "a//b", "./x"} {
			err := Check(&Skill{Name: "review", Files: map[string][]byte{"SKILL.md": []byte(goodSkill), rel: []byte("x")}})
			if err == nil {
				t.Fatalf("%s is allowed", rel)
			}
		}
	})
	t.Run("more files than allowed, a bad name, no description, no SKILL.md", func(t *testing.T) {
		files := map[string][]byte{"SKILL.md": []byte(goodSkill)}
		for i := 0; i < MaxFiles; i++ {
			files[fmt.Sprintf("f/%d", i)] = nil
		}
		if err := Check(&Skill{Name: "review", Files: files}); err == nil {
			t.Fatal("too many files")
		}
		for _, name := range []string{"Review", "-x", "a_b", strings.Repeat("a", 65), ""} {
			if err := Check(&Skill{Name: name, Files: map[string][]byte{"SKILL.md": []byte(strings.Replace(goodSkill, "review", name, 1))}}); err == nil {
				t.Fatalf("%q is a name", name)
			}
		}
		if err := Check(&Skill{Name: "review", Files: map[string][]byte{"SKILL.md": []byte("---\nname: review\n---\n")}}); err == nil {
			t.Fatal("no description")
		}
		if err := Check(&Skill{Name: "review", Files: map[string][]byte{"README.md": []byte(goodSkill)}}); err == nil {
			t.Fatal("no SKILL.md")
		}
	})
}

func TestReadPathTakesOneSkillOrAFolderOfThem(t *testing.T) {
	fsys := sys.OSFS{NoSync: true}
	root := t.TempDir()
	writeSkill(t, filepath.Join(root, "review"), map[string]string{"SKILL.md": goodSkill})
	writeSkill(t, filepath.Join(root, "plan"), map[string]string{"SKILL.md": strings.ReplaceAll(goodSkill, "review", "plan")})
	writeSkill(t, filepath.Join(root, ".git"), map[string]string{"HEAD": "x"})
	all, err := ReadPath(fsys, root)
	if err != nil || len(all) != 2 || all[0].Name != "plan" || all[1].Name != "review" {
		t.Fatalf("a folder of skills: %+v %v", all, err)
	}
	one, err := ReadPath(fsys, filepath.Join(root, "review"))
	if err != nil || len(one) != 1 || one[0].Name != "review" {
		t.Fatalf("one skill: %+v %v", one, err)
	}
	if _, err := ReadPath(fsys, filepath.Join(root, ".git")); err == nil {
		t.Fatal("a folder without skills is refused")
	}
}

// The hard link, the file-and-folder, the dot-name and the description limit are each refused alone.
func TestTheCheckRefusesEachLimitOnItsOwn(t *testing.T) {
	fsys := sys.OSFS{NoSync: true}
	t.Run("a hard link", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "review")
		writeSkill(t, dir, map[string]string{"SKILL.md": goodSkill, "a.txt": "x\n"})
		if err := os.Link(filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadDir(fsys, dir); err == nil || !strings.Contains(err.Error(), "hard link") {
			t.Fatalf("a hard link: %v", err)
		}
	})
	t.Run("a file that is a folder too", func(t *testing.T) {
		err := Check(&Skill{Name: "review", Files: map[string][]byte{"SKILL.md": []byte(goodSkill), "a": nil, "a/b": nil}})
		if err == nil || !strings.Contains(err.Error(), "a file and a folder") {
			t.Fatalf("a file and a folder: %v", err)
		}
	})
	t.Run("a dot-name inside the skill", func(t *testing.T) {
		for _, rel := range []string{".env", "a/.hidden"} {
			err := Check(&Skill{Name: "review", Files: map[string][]byte{"SKILL.md": []byte(goodSkill), rel: nil}})
			if err == nil || !strings.Contains(err.Error(), "starting with a dot") {
				t.Fatalf("%s: %v", rel, err)
			}
		}
	})
	t.Run("a description one character too long", func(t *testing.T) {
		long := func(n int) []byte {
			return []byte("---\nname: review\ndescription: " + strings.Repeat("é", n) + "\n---\n")
		}
		if err := Check(&Skill{Name: "review", Files: map[string][]byte{"SKILL.md": long(MaxDescription + 1)}}); err == nil ||
			!strings.Contains(err.Error(), "longer than") {
			t.Fatalf("too long: %v", err)
		}
		if err := Check(&Skill{Name: "review", Files: map[string][]byte{"SKILL.md": long(MaxDescription)}}); err != nil {
			t.Fatalf("%d characters are allowed: %v", MaxDescription, err)
		}
		ascii := []byte("---\nname: review\ndescription: " + strings.Repeat("a", MaxDescription+1) + "\n---\n")
		if err := Check(&Skill{Name: "review", Files: map[string][]byte{"SKILL.md": ascii}}); err == nil {
			t.Fatal("an ASCII description one character too long is allowed")
		}
	})
}
