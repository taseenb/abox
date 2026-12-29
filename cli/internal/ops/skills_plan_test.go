package ops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSkills(t *testing.T, d Deps, a SkillsWriteArgs) (any, error) {
	t.Helper()
	return Do(context.Background(), d, Must("skills.write"), a)
}

// skills.write's plan step: each file's whole text, and for a skill that exists the diff; it writes nothing,
// and its apply carries its digest.
func TestSkillsWritePlansFirst(t *testing.T) {
	t.Parallel()
	d, dir := skillsWorld(t)
	put := SkillsWriteArgs{Put: []SkillPut{{Name: "review", Source: "abox ask", Files: map[string][]byte{"SKILL.md": []byte(reviewSkill)}}},
		Step: StepPlan}
	res, err := writeSkills(t, d, put)
	if err != nil {
		t.Fatal(err)
	}
	p := res.(*SkillsPlanned)
	if p.Digest == "" || len(p.Skills) != 1 || p.Skills[0].Name != "review" || p.Skills[0].Action != "add" ||
		len(p.Skills[0].Files) != 1 || p.Skills[0].Files[0].Path != "SKILL.md" || p.Skills[0].Files[0].Text != reviewSkill ||
		len(p.Skills[0].Diff) != 0 {
		t.Fatalf("the plan %+v", p)
	}
	if _, err := os.Stat(filepath.Join(dir, "review")); !os.IsNotExist(err) {
		t.Fatalf("the plan wrote the skill: %v", err)
	}

	apply := put
	apply.Step, apply.Digest = StepApply, p.Digest
	if _, err := writeSkills(t, d, apply); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "review", "SKILL.md")); string(data) != reviewSkill {
		t.Fatalf("the apply wrote %q", data)
	}
	// the same apply again: the store changed since its plan
	if _, err := writeSkills(t, d, apply); KindOf(err) != KindConflict || !strings.Contains(err.Error(), "plan") {
		t.Fatalf("a stale plan's apply: %v", err)
	}

	v2 := strings.Replace(reviewSkill, "# review", "# review v2", 1)
	put.Put[0].Files["SKILL.md"] = []byte(v2)
	res, err = writeSkills(t, d, put)
	if err != nil {
		t.Fatal(err)
	}
	p = res.(*SkillsPlanned)
	diff := strings.Join(p.Skills[0].Diff, "\n")
	if p.Skills[0].Action != "replace" || p.Skills[0].Files[0].Text != v2 || !strings.Contains(diff, "-# review\n+# review v2") {
		t.Fatalf("a replace's plan %+v", p)
	}

	res, err = writeSkills(t, d, SkillsWriteArgs{Remove: []string{"review"}, Step: StepPlan})
	if err != nil {
		t.Fatal(err)
	}
	if p := res.(*SkillsPlanned); len(p.Skills) != 1 || p.Skills[0].Action != "remove" || len(p.Skills[0].Files) != 0 {
		t.Fatalf("a remove's plan %+v", p)
	}
	if _, err := os.Stat(filepath.Join(dir, "review", "SKILL.md")); err != nil {
		t.Fatalf("the remove's plan removed it: %v", err)
	}
}

// The plan refuses what the write refuses; an apply needs a digest, a plan takes none.
func TestSkillsWritesPlanRefusesAsItsWriteDoes(t *testing.T) {
	t.Parallel()
	d, _ := skillsWorld(t)
	for _, c := range []struct {
		a    SkillsWriteArgs
		kind Kind
	}{
		{SkillsWriteArgs{Put: []SkillPut{{Name: "Bad", Files: map[string][]byte{"SKILL.md": []byte(reviewSkill)}}}, Step: StepPlan}, KindRefused},
		{SkillsWriteArgs{Remove: []string{"nosuch"}, Step: StepPlan}, KindRefused},
		{SkillsWriteArgs{Remove: []string{"review"}, Step: StepPlan, Digest: "x"}, KindBadRequest},
		{SkillsWriteArgs{Remove: []string{"review"}, Step: StepApply}, KindBadRequest},
		{SkillsWriteArgs{Remove: []string{"review"}, Step: "maybe"}, KindBadRequest},
	} {
		if _, err := writeSkills(t, d, c.a); KindOf(err) != c.kind {
			t.Errorf("%+v: %v, want %s", c.a, err, c.kind)
		}
	}
}

// The plan's digest binds what it shows: an apply with other files, or another skill removed, under the
// plan's digest is refused as a conflict and writes nothing; the planned files apply.
func TestSkillsWritesApplyIsThePlansFiles(t *testing.T) {
	t.Parallel()
	d, dir := skillsWorld(t)
	put := SkillsWriteArgs{Put: []SkillPut{{Name: "review", Source: "abox ask", Files: map[string][]byte{"SKILL.md": []byte(reviewSkill)}}},
		Step: StepPlan}
	res, err := writeSkills(t, d, put)
	if err != nil {
		t.Fatal(err)
	}
	digest := res.(*SkillsPlanned).Digest
	other := strings.Replace(reviewSkill, "# review", "# review, not the one planned", 1)
	swapped := SkillsWriteArgs{Put: []SkillPut{{Name: "review", Source: "abox ask", Files: map[string][]byte{"SKILL.md": []byte(other)}}},
		Step: StepApply, Digest: digest}
	if _, err := writeSkills(t, d, swapped); KindOf(err) != KindConflict || !strings.Contains(err.Error(), "plan") {
		t.Fatalf("an apply of files its plan did not show: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "review")); !os.IsNotExist(err) {
		t.Fatalf("the refused apply wrote the skill: %v", err)
	}
	apply := put
	apply.Step, apply.Digest = StepApply, digest
	if _, err := writeSkills(t, d, apply); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "review", "SKILL.md")); string(data) != reviewSkill {
		t.Fatalf("the apply wrote %q", data)
	}
	// a remove its plan did not show is refused too
	notes := []SkillPut{{Name: "notes", Source: "abox ask", Files: map[string][]byte{"SKILL.md": []byte(strings.ReplaceAll(reviewSkill, "review", "notes"))}}}
	if res, err = writeSkills(t, d, SkillsWriteArgs{Put: notes, Step: StepPlan}); err != nil {
		t.Fatal(err)
	}
	removing := SkillsWriteArgs{Put: notes, Remove: []string{"review"}, Step: StepApply, Digest: res.(*SkillsPlanned).Digest}
	if _, err := writeSkills(t, d, removing); KindOf(err) != KindConflict || !strings.Contains(err.Error(), "plan") {
		t.Fatalf("an apply that removes what its plan kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "review", "SKILL.md")); err != nil {
		t.Fatalf("the refused apply removed the skill: %v", err)
	}
}

// A plan whose every skill is the one the box holds, with nothing removed, says it changes nothing; one
// that adds a skill, or changes one, does not.
func TestASkillsPlanOfWhatTheBoxHoldsIsUnchanged(t *testing.T) {
	t.Parallel()
	d, _ := skillsWorld(t)
	files := func(text string) map[string][]byte { return map[string][]byte{"SKILL.md": []byte(text)} }
	put := SkillsWriteArgs{Put: []SkillPut{{Name: "review", Source: "abox ask", Files: files(reviewSkill)}}, Step: StepPlan}
	res, err := writeSkills(t, d, put)
	if err != nil {
		t.Fatal(err)
	}
	if res.(*SkillsPlanned).Unchanged {
		t.Fatal("a new skill's plan says it changes nothing")
	}
	apply := put
	apply.Step, apply.Digest = StepApply, res.(*SkillsPlanned).Digest
	if _, err := writeSkills(t, d, apply); err != nil {
		t.Fatal(err)
	}
	if res, err = writeSkills(t, d, put); err != nil || !res.(*SkillsPlanned).Unchanged {
		t.Fatalf("the skill as the box holds it: %v %+v", err, res)
	}
	v2 := SkillsWriteArgs{Put: []SkillPut{{Name: "review", Source: "abox ask", Files: files(strings.Replace(reviewSkill, "# review", "# review v2", 1))}},
		Step: StepPlan}
	if res, err = writeSkills(t, d, v2); err != nil || res.(*SkillsPlanned).Unchanged {
		t.Fatalf("a changed skill: %v %+v", err, res)
	}
}
