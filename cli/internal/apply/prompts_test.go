package apply

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
)

// A check failure stops the apply before any change; agent bodies and run templates are not server inputs.

func promptsWorld(t *testing.T) (*world, string) {
	t.Helper()
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "provider_deepseek")
	src := PromptsSourceOf(filepath.Join(w.root, "home", "tester"))
	w.b.PromptsSource = src
	if err := w.b.EnsureRootDir(filepath.Join(w.root, "etc", "abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	return w, src
}

func putPrompt(t *testing.T, src, rel, text string) {
	t.Helper()
	p := filepath.Join(src, filepath.FromSlash(rel))
	if text == "" {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// agentText: the OpenCode agent file abox writes for role, as the render pin holds it.
func agentText(t *testing.T, role string) string {
	t.Helper()
	data, err := clitest.ReadGolden(t, filepath.Join(repo(t), "cli", "testdata", "render", "plain", "agents", role+".md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func treeText(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repo(t), filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func sourceSet(t *testing.T, w *world) *box.PromptSet {
	t.Helper()
	set, _, err := w.b.sourcePrompts()
	if err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	return set
}

func TestThePromptsPlan(t *testing.T) {
	w, src := promptsWorld(t)
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	for _, u := range []string{serverUnit, agentUnit} {
		writeFile(t, filepath.Join(w.b.P.Systemd, u), "unit\n")
	}
	if p := w.b.PlanFor(w.b.P.ConfigDeployed); acting(p) != nil || len(p.Units) != 2 || p.Prompts == nil || p.Prompts.Present {
		t.Fatalf("the baseline: %q %+v", unitLines(p), p.Prompts)
	}
	build := strings.Replace(treeText(t, "config/prompts/build.md"), "{{TRIAGE_JSON}}", "(no plan)", 1) + "Keep the diff small.\n"
	_, reviewer, _ := box.SplitFrontMatter([]byte(treeText(t, "config/roles/reviewer.md")))
	putPrompt(t, src, "run/build.md", build)
	putPrompt(t, src, "base/run/build.md", treeText(t, "config/prompts/build.md"))

	p := w.b.PlanFor(w.b.P.ConfigDeployed)
	if !p.Valid || p.Prompts == nil || p.Prompts.Source != src || !p.Prompts.Present || len(p.Prompts.Changes) != 1 {
		t.Fatalf("plan: %+v %+v", p, p.Prompts)
	}
	c := p.Prompts.Changes[0]
	if c.Op != "+" || c.Name != "run/build" || c.BaseOnly || len(c.Diff) < 4 || c.Diff[0] != "--- abox's default of run/build" ||
		c.Diff[1] != "+++ "+src+"/run/build.md" || !containsLine(c.Diff, "+Keep the diff small.") {
		t.Errorf("the change: %+v", c)
	}
	if len(p.Prompts.Warnings) != 1 || p.Prompts.Warnings[0] != "run/build: the agent will no longer see the triage's plan: {{TRIAGE_JSON}}" {
		t.Errorf("warnings %q", p.Prompts.Warnings)
	}
	if acting(p) != nil {
		t.Errorf("a run template acts on %q", acting(p))
	}
	w.out.Reset()
	w.err.Reset()
	w.b.PrintPlan(p)
	got := w.norm(w.out.String())
	for _, want := range []string{"   your prompts (<ROOT>/home/tester/.abox/prompts):\n    + prompt run/build\n        --- abox's default of run/build\n",
		"        +Keep the diff small.\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("printed:\n%s\nwant %q", got, want)
		}
	}
	if !strings.Contains(w.err.String(), "abox: warning: run/build: the agent will no longer see the triage's plan") {
		t.Errorf("the warning: %q", w.err.String())
	}
	if _, err := os.Lstat(PromptsDeployed(w.b.P)); err == nil {
		t.Fatal("the plan deployed")
	}

	if err := w.b.DeployPrompts(sourceSet(t, w)); err != nil {
		t.Fatal(err)
	}
	if p := w.b.PlanFor(w.b.P.ConfigDeployed); len(p.Prompts.Changes) != 0 || acting(p) != nil {
		t.Errorf("deployed, the plan still changes: %+v", p.Prompts)
	}
	w.out.Reset()
	w.b.PrintPlan(w.b.PlanFor(w.b.P.ConfigDeployed))
	if !strings.Contains(w.out.String(), "   your prompts are unchanged\n") {
		t.Errorf("unchanged: %s", w.out.String())
	}
	putPrompt(t, src, "agent/reviewer.md", strings.TrimLeft(string(reviewer), "\n")+"Check the tests first.\n")
	putPrompt(t, src, "base/run/build.md", "an older default\n")
	p = w.b.PlanFor(w.b.P.ConfigDeployed)
	if len(p.Prompts.Changes) != 2 || acting(p) != nil {
		t.Fatalf("plan: %+v %q", p.Prompts, unitLines(p))
	}
	if c := p.Prompts.Changes[0]; c.Name != "run/build" || c.Op != "~" || !c.BaseOnly || len(c.Diff) != 0 {
		t.Errorf("the base: %+v", c)
	}
	if c := p.Prompts.Changes[1]; c.Name != "agent/reviewer" || c.Op != "+" || !containsLine(c.Diff, "+Check the tests first.") {
		t.Errorf("the agent: %+v", c)
	}
	w.out.Reset()
	w.b.PrintPlan(p)
	if got := w.norm(w.out.String()); !strings.Contains(got, "    ~ prompt run/build (the default it was written against)\n    + prompt agent/reviewer\n") ||
		!strings.Contains(got, "   abox-opencode.service: no change\n") {
		t.Errorf("printed:\n%s", got)
	}
	putPrompt(t, src, "agent/reviewer.md", "")
	putPrompt(t, src, "run/build.md", "")
	putPrompt(t, src, "base/run/build.md", "")
	p = w.b.PlanFor(w.b.P.ConfigDeployed)
	if len(p.Prompts.Changes) != 1 || p.Prompts.Present || acting(p) != nil {
		t.Fatalf("removed: %+v", p.Prompts)
	}
	if c := p.Prompts.Changes[0]; c.Op != "-" || c.Name != "run/build" || c.Diff[1] != "+++ abox's default of run/build" {
		t.Errorf("the removal: %+v", c)
	}

	if js, _ := json.Marshal(p); !strings.Contains(string(js), `"prompts":{"source":`) || strings.Contains(string(js), "null") {
		t.Errorf("JSON: %s", js)
	}
	w.b.PromptsSource = ""
	if p := w.b.PlanFor(w.b.P.ConfigDeployed); p.Prompts != nil {
		t.Errorf("no source, a block: %+v", p.Prompts)
	}
}

func containsLine(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}

func TestThePromptsAreInThePlansDigest(t *testing.T) {
	w, src := promptsWorld(t)
	data, _ := os.ReadFile(w.b.P.ConfigDeployed)
	none := w.b.PlanFor(w.b.P.ConfigDeployed).Digest
	w.b.PromptsSource = ""
	if w.b.PlanFor(w.b.P.ConfigDeployed).Digest != none {
		t.Error("no prompts on either side changed the digest")
	}
	w.b.PromptsSource = src
	putPrompt(t, src, "run/triage.md", "Triage {{ISSUE_JSON}}.\n")
	planned := w.b.PlanFor(w.b.P.ConfigDeployed).Digest
	if planned == none || w.b.stale(planned, data, nil, sourceSet(t, w)) {
		t.Fatalf("digest %s (none %s)", planned, none)
	}
	putPrompt(t, src, "run/triage.md", "Triage {{ISSUE_JSON}} now.\n")
	if !w.b.stale(planned, data, nil, sourceSet(t, w)) {
		t.Error("an override changed since its plan is not stale")
	}
}

func TestDeployingThePrompts(t *testing.T) {
	w, src := promptsWorld(t)
	putPrompt(t, src, "run/triage.md", "Triage {{ISSUE_JSON}}.\n")
	putPrompt(t, src, "base/run/triage.md", treeText(t, "config/prompts/triage.md"))
	before := serverInputs(t, w)
	if err := w.b.DeployPrompts(sourceSet(t, w)); err != nil {
		t.Fatal(err)
	}
	dest := PromptsDeployed(w.b.P)
	if got := listing(t, dest); got != "base/\nbase/run/\nbase/run/triage.md -r--r--r--\nrun/\nrun/triage.md -r--r--r--\n" {
		t.Errorf("deployed:\n%s", got)
	}
	if info, _ := os.Stat(filepath.Join(dest, "run")); info.Mode().Perm() != 0o755 {
		t.Errorf("folder mode %v", info.Mode())
	}
	for _, gone := range []string{".prompts.new", ".prompts.old"} {
		if _, err := os.Lstat(filepath.Join(w.b.P.Etc, gone)); err == nil {
			t.Errorf("%s left behind", gone)
		}
	}
	if !strings.Contains(w.out.String(), "deployed your prompts to "+dest) {
		t.Errorf("said %q", w.out.String())
	}
	if !maps.Equal(serverInputs(t, w), before) {
		t.Error("a run template changed the server's inputs")
	}
	w.out.Reset()
	if err := w.b.DeployPrompts(sourceSet(t, w)); err != nil || !strings.Contains(w.out.String(), "your prompts are up to date") {
		t.Errorf("again: %v %q", err, w.out.String())
	}
	putPrompt(t, src, "base/run/triage.md", "older\n")
	if err := w.b.DeployPrompts(sourceSet(t, w)); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "base", "run", "triage.md")); string(got) != "older\n" {
		t.Errorf("the base: %q", got)
	}
	if err := w.b.DeployPrompts(&box.PromptSet{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dest); err == nil {
		t.Errorf("an empty set left %s", dest)
	}
}

func TestInvalidPromptsRefuseTheApply(t *testing.T) {
	w, src := promptsWorld(t)
	putPrompt(t, src, "run/build.md", "Build {{TEST}}.\n")
	deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
	source := filepath.Join(w.root, "admin.json")
	if err := os.WriteFile(source, []byte(strings.Replace(string(deployed), `"prefix": "/abox"`, `"prefix": "/box"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	err := w.b.Apply(source, false)
	said := w.norm(w.err.String())
	if !errors.Is(err, ErrPromptsInvalid) || !strings.Contains(said, "<ROOT>/home/tester/.abox/prompts/run/build.md: line 1: {{TEST}} is not a placeholder of run/build") ||
		!strings.Contains(said, "needs {{ISSUE_JSON}} (the issue)") {
		t.Errorf("%v %s", err, said)
	}
	if now, _ := os.ReadFile(w.b.P.ConfigDeployed); !bytes.Equal(now, deployed) || w.b.Started {
		t.Error("the config was deployed")
	}
	p := w.b.PlanFor(source)
	if p.Valid || len(p.Problems) != 2 || !strings.HasSuffix(p.Problems[0].Path, "/.abox/prompts/run/build.md") {
		t.Errorf("plan: %+v", p.Problems)
	}
	// a link in the source is refused, never followed
	putPrompt(t, src, "run/build.md", "")
	if err := os.Symlink("/etc/passwd", filepath.Join(src, "run", "build.md")); err != nil {
		t.Fatal(err)
	}
	w.err.Reset()
	if err := w.b.Apply(source, false); !errors.Is(err, ErrPromptsInvalid) || !strings.Contains(w.err.String(), "A link") {
		t.Errorf("a link: %v %s", err, w.err.String())
	}
}

func TestAnAgentIsRenderedWithTheAdminsBody(t *testing.T) {
	w, src := promptsWorld(t)
	w.env["PATH"] = os.Getenv("PATH")
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	before := serverInputs(t, w)
	putPrompt(t, src, "agent/reviewer.md", "Review the change.\n\n---\n\nThen say so.\n")
	if err := w.b.DeployPrompts(sourceSet(t, w)); err != nil {
		t.Fatal(err)
	}
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	tree := agentText(t, "reviewer")
	front, _, _ := box.SplitFrontMatter([]byte(tree))
	dir := filepath.Join(ocDir(w.b), "agents")
	got, _ := os.ReadFile(filepath.Join(dir, "reviewer.md"))
	if string(got) != string(front)+"Review the change.\n\n---\n\nThen say so.\n" {
		t.Errorf("reviewer.md:\n%s", got)
	}
	if info, _ := os.Stat(filepath.Join(dir, "reviewer.md")); info.Mode().Perm() != 0o444 {
		t.Errorf("mode %v", info.Mode())
	}
	if lead, _ := os.ReadFile(filepath.Join(dir, "lead.md")); string(lead) != agentText(t, "lead") {
		t.Error("lead.md is not the tree's")
	}
	if after := serverInputs(t, w); !maps.Equal(after, before) {
		t.Errorf("the body changed the server's inputs: %v", after)
	}
	if err := w.b.DeployPrompts(&box.PromptSet{}); err != nil {
		t.Fatal(err)
	}
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "reviewer.md")); string(got) != tree {
		t.Errorf("reset: %q", got)
	}
}

func acting(p *Plan) []string {
	var out []string
	for _, u := range p.Units {
		if u.Action != ActionNone {
			out = append(out, u.Line())
		}
	}
	return out
}

func serverInputs(t *testing.T, w *world) map[string]string {
	t.Helper()
	c, ok := ext.CoreOfUnit(ext.CoreUnitsFor(serverUnit, ocInputs), serverUnit)
	if !ok {
		t.Fatal("no OpenCode server among the core's units")
	}
	return w.b.CoreInputs(c)
}
