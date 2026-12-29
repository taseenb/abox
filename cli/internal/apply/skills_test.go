package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/skills"
)

const demoManifest = `{"id": "demo", "version": "1.0.0", "name": "Demo", "description": "An extension with a skill.", "icon": "icon.png"}`

func skillText(name string) string {
	return "---\nname: " + name + "\ndescription: Use " + name + " when asked.\n---\n\n# " + name + "\n"
}

func storeManifest(t *testing.T, p box.Paths) skills.Manifest {
	t.Helper()
	var m skills.Manifest
	data, err := os.ReadFile(skills.ManifestFile(p))
	if err != nil {
		return skills.Manifest{}
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// An extension's skills/NAME/ lands in the store as ext:ID's; removal drops it; an admin skill's name refuses it.
func TestAnExtensionsSkillLandsInTheStoreOwned(t *testing.T) {
	w := newPluginWorld(t)
	src := t.TempDir()
	w.b.Src = src
	w.write(filepath.Join(src, "extensions", "demo", "extension.json"), demoManifest, 0o644)
	w.write(filepath.Join(src, "extensions", "demo", "icon.png"), string(ext.PlaceholderIcon()), 0o644)
	w.write(filepath.Join(src, "extensions", "demo", "skills", "x", "SKILL.md"), skillText("x"), 0o644)
	w.write(filepath.Join(src, "extensions", "demo", "skills", "x", "refs", "a.md"), "a\n", 0o755)
	w.write(w.b.P.ConfigDeployed, `{"extensions": {"demo": {}}}`, 0o644)
	if err := w.b.ConvergeSkills(); err != nil {
		t.Fatal(err)
	}
	store := box.SkillsStore(w.b.P)
	if got := w.read(filepath.Join(store, "x", "SKILL.md")); got != skillText("x") {
		t.Fatalf("the store's copy: %q", got)
	}
	if info, err := os.Stat(filepath.Join(store, "x", "refs", "a.md")); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("a file of the skill: %v %v", info, err)
	}
	rec := storeManifest(t, w.b.P).Skills["x"]
	if skills.ExtensionOf(rec.Owner) != "demo" {
		t.Fatalf("the manifest's row: %+v", rec)
	}
	if err := w.b.ConvergeSkills(); err != nil {
		t.Fatal(err)
	}
	w.write(w.b.P.ConfigDeployed, `{}`, 0o644)
	if err := w.b.ConvergeSkills(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(store, "x")); !os.IsNotExist(err) {
		t.Fatalf("the removed extension's skill is still there: %v", err)
	}
	if _, ok := storeManifest(t, w.b.P).Skills["x"]; ok {
		t.Fatal("the manifest still lists x")
	}
	s, err := skills.Open(w.b.S.FS, w.b.P, w.b.Agents(), false, w.b.now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Put(skills.Skill{Name: "x", Files: map[string][]byte{"SKILL.md": []byte(skillText("x"))}}, skills.OwnerAdmin, "local"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	cfg := box.ConfigFrom(mustDoc(t, `{"extensions": {"demo": {}}}`))
	lines := CheckExtensions(w.b.S.FS, src, w.b.P, "config.json", cfg)
	if !strings.Contains(strings.Join(lines, "\n"), "skill x") {
		t.Fatalf("a clash with an admin skill: %v", lines)
	}
}

func mustDoc(t *testing.T, text string) any {
	t.Helper()
	doc, err := box.ParseDoc([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// With claude-code, the apply makes ~/.claude (the agents', 0700) and root's ~/.claude/skills link, even without skills.
func TestClaudeCodeGetsItsSkillsLinkAtTheApply(t *testing.T) {
	w := newPluginWorld(t)
	w.write(w.b.P.ConfigDeployed, `{"extensions": {"claude-code": {}}}`, 0o644)
	if err := w.b.ConvergeSkills(); err != nil {
		t.Fatal(err)
	}
	a := w.b.Agents()
	if info, err := os.Lstat(filepath.Join(a.Home, ".claude")); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("~/.claude: %v %v", info, err)
	}
	if got, err := os.Readlink(filepath.Join(a.Home, ".claude", "skills")); err != nil || got != skills.Dir(a) {
		t.Fatalf("~/.claude/skills = %q, %v", got, err)
	}
	w = newPluginWorld(t)
	w.write(w.b.P.ConfigDeployed, `{"extensions": {"opencode": {}}}`, 0o644)
	if err := w.b.ConvergeSkills(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(w.b.Agents().Home, ".claude")); !os.IsNotExist(err) {
		t.Fatalf("~/.claude made for OpenCode: %v", err)
	}
}
