package diag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

func promptsWorld(t *testing.T, phase2 bool) *doctorWorld {
	t.Helper()
	w := newDoctorWorld(t)
	if !phase2 {
		w = newDoctorWorldWithoutPhase2(t)
	}
	for _, p := range box.Prompts {
		data, err := os.ReadFile(filepath.Join(w.repo, filepath.FromSlash(p.Default)))
		if err != nil {
			t.Fatal(err)
		}
		w.write("opt/abox/"+p.Default, string(data), 0o444)
		// an agent prompt's front matter (the opencode extension's) is there already: opt/abox/extensions links to the
		// repository's extensions (newDoctorWorld), so a write there would rewrite the repository's file under every other
		// package's test reading it (extcmd's plan digests read extensions/opencode)
	}
	return w
}

func (w *doctorWorld) defaultOf(name string) string {
	w.t.Helper()
	p, _ := box.PromptByName(name)
	data, err := os.ReadFile(filepath.Join(w.p.Tree, filepath.FromSlash(p.Default)))
	if err != nil {
		w.t.Fatal(err)
	}
	if p.Kind == box.PromptAgent {
		_, body, _ := box.SplitFrontMatter(data)
		return string(body)
	}
	return string(data)
}

func (w *doctorWorld) prompts(files map[string]string) {
	w.t.Helper()
	for rel, text := range files {
		w.write("home/tester/.abox/prompts/"+rel, text, 0o600)
		w.write("etc/abox/prompts/"+rel, text, 0o444)
	}
}

func TestCheckPromptsSaysNothingOnABoxWithoutPrompts(t *testing.T) {
	w := promptsWorld(t, true)
	wantChecks(t, w.checkup((*Doctor).checkPrompts).Checks)

	w = promptsWorld(t, true)
	if err := os.MkdirAll(filepath.Join(w.root, "home/tester/.abox/prompts"), 0o700); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkPrompts).Checks,
		ok("prompts", "abox's defaults (no overrides in "+w.p.Etc+"/prompts)"))
}

func TestCheckPromptsStates(t *testing.T) {
	w := promptsWorld(t, true)
	w.prompts(map[string]string{
		"run/build.md": "mine {{ISSUE_JSON}}\n", "base/run/build.md": w.defaultOf("run/build"),
		"agent/lead.md": "my lead\n", "base/agent/lead.md": w.defaultOf("agent/lead"),
	})
	wantChecks(t, w.checkup((*Doctor).checkPrompts).Checks,
		ok("prompts", "2 of yours in "+w.p.Etc+"/prompts: run/build, agent/lead"))

	// a release changed agent/lead's default since it was written; run/triage has no base
	w = promptsWorld(t, true)
	w.prompts(map[string]string{
		"run/triage.md": "my triage {{ISSUE_JSON}}\n",
		"run/build.md":  "mine {{ISSUE_JSON}}\n", "base/run/build.md": w.defaultOf("run/build"),
		"agent/lead.md": "my lead\n", "base/agent/lead.md": "an older default\n",
	})
	wantChecks(t, w.checkup((*Doctor).checkPrompts).Checks,
		warn("prompts", "run/triage: yours, with an unknown base. Run sudo abox prompts keep run/triage to record abox's current default as its base"),
		warn("prompts", "agent/lead: abox's default changed since you wrote yours. See abox prompts diff agent/lead --change, then edit, keep or reset yours"))
}

func TestCheckPromptsDriftAndProblems(t *testing.T) {
	w := promptsWorld(t, true)
	w.prompts(map[string]string{"run/build.md": "mine {{ISSUE_JSON}}\n", "base/run/build.md": w.defaultOf("run/build")})
	w.write("home/tester/.abox/prompts/run/build.md", "edited {{ISSUE_JSON}}\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkPrompts).Checks,
		warn("prompts drift", "the admin source differs from the deployed configuration. Run sudo abox config sync"))

	w = promptsWorld(t, true)
	w.write("etc/abox/prompts/run/build.md", "mine {{ISSUE_JSON}}\n", 0o444)
	w.write("etc/abox/prompts/base/run/build.md", w.defaultOf("run/build"), 0o444)
	wantChecks(t, w.checkup((*Doctor).checkPrompts).Checks,
		warn("prompts drift", "the admin source differs from the deployed configuration. Run sudo abox config sync"))

	w = promptsWorld(t, true)
	w.prompts(map[string]string{"run/build.md": "mine {{ISSUE_JSON}}\n", "base/run/build.md": w.defaultOf("run/build")})
	w.write("home/tester/.abox/prompts/run/build.md", "no task\n", 0o600)
	source := filepath.Join(w.root, "home/tester/.abox/prompts")
	checks := w.checkup((*Doctor).checkPrompts).Checks
	if len(checks) != 1 || checks[0].Status != StatusFail || checks[0].Name != "prompts" ||
		!strings.HasPrefix(checks[0].Detail, source+"/run/build.md: ") ||
		!strings.HasSuffix(checks[0].Detail, ". Until you fix it, sudo abox config sync refuses your prompts") {
		t.Errorf("got %s", showChecks(checks))
	}

	w = promptsWorld(t, true)
	w.write("etc/abox/prompts/run/other.md", "x\n", 0o444)
	checks = w.checkup((*Doctor).checkPrompts).Checks
	want := "abox's default prompts are in use: " + w.p.Etc + "/prompts/run/other.md: "
	if len(checks) != 1 || checks[0].Status != StatusFail || !strings.HasPrefix(checks[0].Detail, want) ||
		!strings.HasSuffix(checks[0].Detail, ". Run sudo abox config sync") {
		t.Errorf("got %s", showChecks(checks))
	}

	w = promptsWorld(t, true)
	w.prompts(map[string]string{"run/build.md": "mine {{ISSUE_JSON}}\n"})
	_ = os.Remove(filepath.Join(w.p.Tree, "config", "prompts", "triage.md"))
	wantChecks(t, w.checkup((*Doctor).checkPrompts).Checks,
		fail("prompts", "abox's default of run/triage is missing: "+filepath.Join(w.p.Tree, "config", "prompts", "triage.md")))
}
