package firstparty

import (
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/skills"
)

func TestNamesAreBothSkills(t *testing.T) {
	if got := Names(); !slices.Equal(got, []string{"abox", "abox-extension-developer"}) {
		t.Fatalf("Names() = %q", got)
	}
	Names()[0] = "changed"
	if Names()[0] != "abox" {
		t.Fatal("Names() hands out its own slice")
	}
}

// Each skill is one an agent reads: its folder's name in its front matter, a description, the store's limits, this
// version named, no mark left, and the references the plan names.
func TestEachSkillIsAValidSkillOfThisVersion(t *testing.T) {
	wantRefs := map[string][]string{
		"abox": {"references/commands.md", "references/config.md"},
		"abox-extension-developer": {"references/sandbox.md", "references/example-tool/extension.json",
			"references/example-tool/README.md", "references/example-tool/skills/example-tool/SKILL.md"},
	}
	for _, name := range Names() {
		text, refs, err := Skill(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		files := map[string][]byte{"SKILL.md": []byte(text)}
		for p, data := range refs {
			files[p] = []byte(data)
		}
		sk := skills.Skill{Name: name, Files: files}
		if err := skills.Check(&sk); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if v := Version([]byte(text)); v != buildinfo.Version {
			t.Errorf("%s: SKILL.md names abox %q, want %q", name, v, buildinfo.Version)
		}
		for p, data := range files {
			if strings.Contains(string(data), VersionMark) {
				t.Errorf("%s: %s keeps the version mark", name, p)
			}
		}
		for _, p := range wantRefs[name] {
			if refs[p] == "" {
				t.Errorf("%s: no %s", name, p)
			}
		}
	}
}

func TestRenderPutsTheVersionInEveryFile(t *testing.T) {
	files, err := Render("abox-extension-developer", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.IsSortedFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) }) {
		t.Error("the files are not sorted by path")
	}
	for _, f := range files {
		if f.Path == "SKILL.md" && Version(f.Data) != "1.2.3" {
			t.Errorf("SKILL.md names abox %q", Version(f.Data))
		}
		if f.Path == "references/sandbox.md" && !strings.Contains(string(f.Data), "(abox 1.2.3)") {
			t.Error("references/sandbox.md is not this version's")
		}
	}
}

func TestAnUnknownSkillNamesTheKnownOnes(t *testing.T) {
	_, _, err := Skill("nope")
	if err == nil || !strings.Contains(err.Error(), "abox, abox-extension-developer") {
		t.Fatalf("Skill(nope): %v", err)
	}
}

func TestVersion(t *testing.T) {
	for text, want := range map[string]string{
		"---\nname: x\nmetadata:\n  abox-version: \"0.9.2\"\n---\n": "0.9.2",
		"---\nname: x\nmetadata:\n  abox-version: 0.9.3-dev\n---\n": "0.9.3-dev",
		"---\nname: x\n---\n  abox-version: \"9\"\n":                "",
		"no front matter\n  abox-version: \"9\"\n":                  "",
	} {
		if got := Version([]byte(text)); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// The developer skill teaches the entry model (one-file scaffold, exports, inline content), pages and operations, and
// no separate layout of hooks.
func TestTheDeveloperSkillTeachesTheEntry(t *testing.T) {
	text, _, err := Skill("abox-extension-developer")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"main.ts", "`abox ext types`", `"content"`, "--typecheck", "--skill", "ctx.answer",
		"checks.NAME", `"backup": true`, "page.ts", "/kit/abox.js", "web.ops", "abox ext op ID NAME",
		"abox skills export abox-extension-developer"} {
		if !strings.Contains(text, want) {
			t.Errorf("SKILL.md does not say %s", want)
		}
	}
	for _, gone := range []string{"web/app.js", "services/NAME.ts", "files/", "a `README.md`", "ext skill"} {
		if strings.Contains(text, gone) {
			t.Errorf("SKILL.md still says %s", gone)
		}
	}
}
