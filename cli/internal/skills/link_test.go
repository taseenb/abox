package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// linkStore: a store whose real folder is root's state (outside the agents' home), its mount point in the home.
func linkStore(t *testing.T) (*Store, string, *[]string) {
	t.Helper()
	home, state := t.TempDir(), t.TempDir()
	p := box.Paths{Root: state, StateDir: filepath.Join(state, "var", "lib", "abox"), Home: filepath.Join(state, "admin")}
	var said []string
	s, err := Open(sys.OSFS{}, p, box.AgentAccount{Home: home}, false, func() time.Time { return time.Unix(1e9, 0).UTC() })
	if err != nil {
		t.Fatal(err)
	}
	s.Info = func(format string, a ...any) { said = append(said, fmt.Sprintf(format, a...)) }
	s.LinkRels = []string{".claude/skills"} // Claude Code's skills_link (its manifest's, read from the deployed configuration)
	t.Cleanup(s.Close)
	return s, home, &said
}

// ~/.claude/skills becomes the store's link once ~/.claude exists, pointing at ~/.agents/skills.
func TestLinkClaudeLinksTheStoreIntoClaudesFolder(t *testing.T) {
	s, home, _ := linkStore(t)
	if err := s.ensureRoot(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(home, ".claude")); !os.IsNotExist(err) {
		t.Fatalf("~/.claude was made without Claude Code: %v", err)
	}
	if err := os.Mkdir(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	// an empty folder the agents left there is replaced
	if err := os.Mkdir(s.HarnessLinks()[0], 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.ensureRoot(); err != nil {
		t.Fatal(err)
	}
	got, err := os.Readlink(s.HarnessLinks()[0])
	if want := filepath.Join(home, ".agents", "skills"); err != nil || got != want {
		t.Fatalf("~/.claude/skills = %q, %v; want a link to %s", got, err, want)
	}
	if err := s.LinkHarness(); err != nil {
		t.Fatalf("a second link: %v", err)
	}
}

// A real, non-empty ~/.claude/skills is moved to the backups with a line, never deleted silently.
func TestLinkClaudeBacksUpAFolderOfSkills(t *testing.T) {
	s, home, said := linkStore(t)
	mine := filepath.Join(home, ".claude", "skills", "mine")
	if err := os.MkdirAll(mine, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "SKILL.md"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.LinkHarness(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(s.HarnessLinks()[0]); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("~/.claude/skills is not the link: %v %v", info, err)
	}
	kept := filepath.Join(s.Backups, "skills-"+"20010909T014640Z", "harness-skills", "mine", "SKILL.md")
	matches, _ := filepath.Glob(filepath.Join(s.Backups, "skills-*", "harness-skills", "mine", "SKILL.md"))
	if len(matches) != 1 {
		t.Fatalf("the agents' skills were not backed up (want like %s): %v", kept, matches)
	}
	if data, _ := os.ReadFile(matches[0]); string(data) != "mine\n" {
		t.Fatalf("the backup holds %q", data)
	}
	if len(*said) != 1 || !strings.Contains((*said)[0], filepath.Dir(filepath.Dir(matches[0]))) {
		t.Fatalf("no line names the backup: %q", *said)
	}
}

// The store lives outside the agents' home; ~/.agents/skills stays an empty mount point.
func TestTheStoreLivesOutsideTheAgentsHome(t *testing.T) {
	s, home, _ := linkStore(t)
	mount := filepath.Join(home, ".agents", "skills")
	if err := s.Put(Skill{Name: "x", Files: map[string][]byte{"SKILL.md": []byte(skill("x"))}}, OwnerAdmin, "t"); err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(s.Dir, home) {
		t.Fatalf("the store %s is in the agents' home", s.Dir)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "x", "SKILL.md")); err != nil {
		t.Errorf("the skill is not in the store: %v", err)
	}
	if entries, err := os.ReadDir(mount); err != nil || len(entries) != 0 {
		t.Fatalf("the mount point holds %v (%v)", entries, err)
	}
}

func skill(name string) string {
	return "---\nname: " + name + "\ndescription: Use " + name + " when asked.\n---\n\n# " + name + "\n"
}

// The link is the harness's manifest skills_link (none: no link), read from the deployed configuration.
func TestTheLinkIsTheHarnesssSkillsLink(t *testing.T) {
	s, home, _ := linkStore(t)
	s.LinkRels = nil
	if err := os.Mkdir(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.ensureRoot(); err != nil || len(s.HarnessLinks()) != 0 {
		t.Fatalf("no skills_link: %q, %v", s.HarnessLinks(), err)
	}
	if _, err := os.Lstat(filepath.Join(home, ".claude", "skills")); !os.IsNotExist(err) {
		t.Fatalf("a link without a skills_link: %v", err)
	}
	if got := box.Harnesses().SkillsLinkOf("claude-code"); got != ".claude/skills" {
		t.Errorf("claude-code's skills_link: %q", got)
	}
	if got := box.Harnesses().SkillsLinkOf("opencode"); got != "" {
		t.Errorf("opencode's: %q", got)
	}
}

// Every harness the configuration holds gets its link, whichever is the default: Claude beside OpenCode has its
// ~/.claude/skills; a harness the configuration does not hold has none.
func TestEveryHarnesssSkillsLinkIsMade(t *testing.T) {
	links := func(doc string) []string {
		d, err := box.ParseDoc([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		return box.Harnesses().SkillsLinksOf(box.ConfigFrom(d))
	}
	for _, doc := range []string{`{"harness":"opencode","extensions":{"opencode":{},"claude-code":{}}}`, `{"harness":"claude-code","extensions":{"opencode":{},"claude-code":{}}}`} {
		if got := links(doc); len(got) != 1 || got[0] != ".claude/skills" {
			t.Errorf("%s: %q", doc, got)
		}
	}
	if got := links(`{"harness":"opencode","extensions":{"opencode":{}}}`); len(got) != 0 {
		t.Errorf("OpenCode alone: %q", got)
	}
}
