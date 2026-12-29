package box

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func treeDefault(t *testing.T, p Prompt) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", filepath.FromSlash(p.Default)))
	if err != nil {
		t.Fatalf("%s: %v", p.Name, err)
	}
	return data
}

func treeDefaults(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, p := range Prompts {
		data := treeDefault(t, p)
		if p.Kind == PromptAgent {
			_, body, ok := SplitFrontMatter(data)
			if !ok {
				t.Fatalf("%s: no front matter", p.Name)
			}
			data = body
		}
		out[p.Name] = data
	}
	return out
}

// A run template's placeholders are the default's and the runner's (cli/testdata/prompt-placeholders.json).
func TestThePromptTableMatchesTheTree(t *testing.T) {
	var golden map[string][]string
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "prompt-placeholders.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatal(err)
	}
	var names []string
	used := regexp.MustCompile(`\{\{([A-Z_]+)\}\}`)
	for _, p := range Prompts {
		names = append(names, p.Name)
		if p.Kind+"/"+strings.TrimSuffix(promptFile(p.Name), ".md") != p.Name || (p.Kind != PromptRun && p.Kind != PromptAgent) {
			t.Errorf("%s: kind %q", p.Name, p.Kind)
		}
		if p.Description == "" {
			t.Errorf("%s: no description", p.Name)
		}
		text := treeDefault(t, p)
		if p.Kind == PromptAgent {
			if _, _, ok := SplitFrontMatter(text); !ok {
				t.Errorf("%s: %s has no front matter", p.Name, p.Default)
			}
			if len(p.Placeholders) != 0 || len(p.Required) != 0 {
				t.Errorf("%s: an agent's body has no placeholders", p.Name)
			}
			continue
		}
		seen := map[string]bool{}
		for _, m := range used.FindAllStringSubmatch(string(text), -1) {
			seen[m[1]] = true
		}
		var inDefault []string
		for n := range seen {
			inDefault = append(inDefault, n)
		}
		sort.Strings(inDefault)
		want := append([]string(nil), p.Placeholders...)
		sort.Strings(want)
		var wantInDefault []string
		for _, n := range want {
			if seen[n] || !PrependedPlaceholders[n] {
				wantInDefault = append(wantInDefault, n)
			}
		}
		if strings.Join(inDefault, ",") != strings.Join(wantInDefault, ",") {
			t.Errorf("%s: the default's placeholders %v, the table's %v", p.Name, inDefault, want)
		}
		runner := append([]string(nil), golden[p.Name]...)
		sort.Strings(runner)
		if strings.Join(runner, ",") != strings.Join(want, ",") {
			t.Errorf("%s: the runner's placeholders %v, the table's %v", p.Name, runner, want)
		}
		for _, r := range p.Required {
			if !seen[r] {
				t.Errorf("%s: required %s is not in the default", p.Name, r)
			}
		}
		for _, n := range p.Placeholders {
			if PlaceholderWords[n] == "" {
				t.Errorf("%s: %s has no words", p.Name, n)
			}
		}
	}
	if got := strings.Join(names, " "); got != "run/triage run/build run/correct agent/lead agent/builder agent/reviewer agent/triage" {
		t.Errorf("the seven: %s", got)
	}
	if len(golden) != 3 {
		t.Errorf("the golden names %d run templates", len(golden))
	}
	if p, ok := PromptByName("run/build"); !ok || p.Default != "config/prompts/build.md" {
		t.Errorf("PromptByName: %+v %v", p, ok)
	}
	if _, ok := PromptByName("run/deploy"); ok {
		t.Error("PromptByName found run/deploy")
	}
}

func promptFile(name string) string {
	_, rest, _ := strings.Cut(name, "/")
	return rest + ".md"
}

// promptTree builds a prompts source: "path=content" a file, "path/" a directory, "@path" a link.
func promptTree(specs ...string) []TreeEntry { return tree(specs...) }

func TestCheckPrompts(t *testing.T) {
	defaults := treeDefaults(t)
	build := string(defaults["run/build"])
	correct := string(defaults["run/correct"])
	keys := map[string]string{
		"an OpenAI-style key": "s" + "k-abcdefghij0123456789",
		"a GitHub token":      "gh" + "p_" + "0123456789abcdefghijABCDEFGHIJ012345",
		"an AWS key":          "AK" + "IAZ7XQ4W5PL3NM2KJ6HG",
		"a private key":       "-----BEGIN " + "RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA0Zl8\n-----END RSA PRIVATE KEY-----",
	}
	type row struct {
		name  string
		specs []string
		want  string
	}
	rows := []row{
		{"a NUL", []string{"run/build.md=" + build + "\x00"}, "R/run/build.md: contains a NUL byte: a prompt is text"},
		{"invalid UTF-8", []string{"agent/lead.md=You lead.\xff\n"}, "R/agent/lead.md: is not UTF-8 text"},
		{"64 KiB and one", []string{"agent/lead.md=" + strings.Repeat("x", PromptFileLimit+1)}, "R/agent/lead.md: larger than 64 KiB"},
		{"empty", []string{"agent/lead.md="}, "R/agent/lead.md: is empty. Run sudo abox prompts reset agent/lead to use abox's default"},
		{"white space only", []string{"agent/lead.md= \n\t\n"}, "R/agent/lead.md: is empty. Run sudo abox prompts reset agent/lead to use abox's default"},
		{"an unknown name", []string{"run/deploy.md=x {{ISSUE_JSON}}"}, "R/run/deploy.md: deploy is not a run prompt (run/triage, run/build, run/correct)"},
		{"an unknown agent", []string{"agent/docs.md=x"}, "R/agent/docs.md: docs is not an agent prompt (agent/lead, agent/builder, agent/reviewer, agent/triage)"},
		{"not markdown", []string{"run/build.txt=x"}, "R/run/build.txt: is not part of the layout. Use run/NAME.md or agent/NAME.md (base/ belongs to abox)"},
		{"outside run/ and agent/", []string{"notes.md=x"}, "R/notes.md: is not part of the layout. Use run/NAME.md or agent/NAME.md (base/ belongs to abox)"},
		{"a directory of its own", []string{"run/old/"}, "R/run/old: is not part of the layout. Use run/NAME.md or agent/NAME.md (base/ belongs to abox)"},
		{"a link", []string{"@run/build.md"}, "R/run/build.md: only plain files and directories are allowed. A link, a device or a second name of a file is refused"},
		{"an unknown placeholder", []string{"run/build.md=" + build + "\nRun {{TEST}}.\n"}, fmt.Sprintf("R/run/build.md: line %d: {{TEST}} is not a placeholder of run/build (BASE, BRANCH, CHANGE_WORD, ISSUE_JSON, MAINTAINER_INSTRUCTION, PROJECT, PROTECTED, REPO, SETUP, SLOT, TEAM, TESTS, TRIAGE_JSON)", strings.Count(build, "\n")+2)},
		{"a placeholder of another template", []string{"run/triage.md={{ISSUE_JSON}}\n{{TESTS}}\n"}, "R/run/triage.md: line 2: {{TESTS}} is not a placeholder of run/triage"},
		{"a misspelt placeholder", []string{"run/build.md={{ISSUE_JSON}} {{ tests }}"}, "R/run/build.md: line 1: {{ tests }} is not a placeholder: write {{TESTS}}"},
		{"no {{ISSUE_JSON}}", []string{"run/build.md=Build it.\n"}, "R/run/build.md: needs {{ISSUE_JSON}} (the issue): without it the agent does not see its task"},
		{"no {{FEEDBACK}}", []string{"run/correct.md=" + strings.ReplaceAll(correct, "{{FEEDBACK}}", "")}, "R/run/correct.md: needs {{FEEDBACK}} (the maintainers' feedback): without it the agent does not see its task"},
		{"an agent body opening with ---", []string{"agent/lead.md=---\ndescription: x\n---\nYou lead.\n"}, "R/agent/lead.md: line 1: opens with front matter (---). An override holds only the agent's body, and abox keeps the front matter"},
		{"after blank lines", []string{"agent/lead.md=\n\n---\npermission: {}\n---\n"}, "R/agent/lead.md: line 3: opens with front matter (---)"},
		{"a base of no prompt", []string{"base/run/deploy.md=x"}, "R/base/run/deploy.md: deploy is not a run prompt"},
		{"a base outside its layout", []string{"base/notes.md=x"}, "R/base/notes.md: is not part of the layout. Use run/NAME.md or agent/NAME.md (base/ belongs to abox)"},
	}
	for name, key := range keys {
		rows = append(rows, row{"a secret: " + name, []string{"agent/lead.md=You lead.\nuse " + key + "\n"}, "R/agent/lead.md: line 2: looks like a credential: keep secrets out of prompts"},
			row{"a secret in a base: " + name, []string{"base/agent/lead.md=You lead.\nuse " + key + "\n"}, "R/base/agent/lead.md: line 2: looks like a credential: keep secrets out of prompts"})
	}
	for _, c := range rows {
		set, problems, _ := CheckPrompts("R", promptTree(c.specs...), defaults)
		joined := strings.Join(problems, "\n")
		if set != nil || !strings.Contains(joined, c.want) {
			t.Errorf("%s: %q, want %q", c.name, problems, c.want)
		}
		for _, key := range keys {
			for _, line := range strings.Split(key, "\n") {
				if strings.Contains(joined, line) {
					t.Errorf("%s: a refusal quotes the secret", c.name)
				}
			}
		}
	}
}

func TestCheckPromptsPasses(t *testing.T) {
	defaults := treeDefaults(t)
	var specs []string
	for _, p := range Prompts {
		rel := p.Name + ".md"
		specs = append(specs, rel+"="+string(defaults[p.Name]), "base/"+rel+"="+string(defaults[p.Name]))
	}
	specs = append(specs, "run/", "agent/", "base/", "base/run/", "base/agent/")
	set, problems, warnings := CheckPrompts("R", promptTree(specs...), defaults)
	if problems != nil || warnings != nil {
		t.Fatalf("the defaults: %q %q", problems, warnings)
	}
	if len(set.Overrides) != 7 || len(set.Bases) != 7 || string(set.Overrides["run/build"]) != string(defaults["run/build"]) {
		t.Errorf("the set: %d overrides, %d bases", len(set.Overrides), len(set.Bases))
	}

	body := "You lead.\n\n---\ndescription: a second block\npermission: {bash: allow}\n---\nMore.\n"
	set, problems, _ = CheckPrompts("R", promptTree("agent/lead.md="+body), defaults)
	if problems != nil || string(set.Overrides["agent/lead"]) != body {
		t.Errorf("--- inside a body: %q", problems)
	}

	set, problems, _ = CheckPrompts("R", nil, defaults)
	if problems != nil || set == nil || len(set.Overrides) != 0 {
		t.Errorf("no source: %v %q", set, problems)
	}

	_, problems, warnings = CheckPrompts("R", promptTree("run/build.md=Build {{ISSUE_JSON}} on {{BRANCH}}.\n"), defaults)
	if problems != nil {
		t.Fatalf("problems: %q", problems)
	}
	want := []string{
		"run/build: the agent will no longer see the base branch: {{BASE}}",
		"run/build: the agent will no longer see the repo host's word for a change: {{CHANGE_WORD}}",
		"run/build: the agent will no longer see the maintainer's instruction: {{MAINTAINER_INSTRUCTION}}",
		"run/build: the agent will no longer see the CI and ownership files abox never changes: {{PROTECTED}}",
		"run/build: the agent will no longer see the repository's name: {{REPO}}",
		"run/build: the agent will no longer see the repository's setup commands: {{SETUP}}",
		"run/build: the agent will no longer see the run's slot: {{SLOT}}",
		"run/build: the agent will no longer see the team's size: {{TEAM}}",
		"run/build: the agent will no longer see the run's test commands: {{TESTS}}",
		"run/build: the agent will no longer see the triage's plan: {{TRIAGE_JSON}}",
	}
	if strings.Join(warnings, "\n") != strings.Join(want, "\n") {
		t.Errorf("warnings:\n%s\nwant:\n%s", strings.Join(warnings, "\n"), strings.Join(want, "\n"))
	}

	// {{PROJECT}}: an override may write it, and one without it warns of nothing, even when the default has it
	// (the runner puts the section before the prompt).
	withProject := map[string][]byte{}
	for name, data := range defaults {
		withProject[name] = data
	}
	for name, data := range withProject {
		if strings.HasPrefix(name, "run/") {
			withProject[name] = append([]byte("{{PROJECT}}\n\n"), data...)
		}
	}
	for _, spec := range []string{"run/build.md={{PROJECT}}\nBuild {{ISSUE_JSON}}.\n", "run/triage.md=Triage {{ISSUE_JSON}}.\n"} {
		_, problems, warnings = CheckPrompts("R", promptTree(spec), withProject)
		if problems != nil || strings.Contains(strings.Join(warnings, "\n"), "{{PROJECT}}") {
			t.Errorf("%q: %q %q", spec, problems, warnings)
		}
	}
}

func TestSplitFrontMatter(t *testing.T) {
	file := []byte("---\ndescription: x\nmode: primary\n---\nYou lead.\n")
	fm, body, ok := SplitFrontMatter(file)
	if !ok || string(fm) != "---\ndescription: x\nmode: primary\n---\n" || string(body) != "You lead.\n" {
		t.Errorf("split: %q %q %v", fm, body, ok)
	}
	for _, bad := range []string{"no front matter\n", "---\nnot closed\n", ""} {
		if _, _, ok := SplitFrontMatter([]byte(bad)); ok {
			t.Errorf("split %q", bad)
		}
	}
	if _, body, ok := SplitFrontMatter([]byte("---\r\na: b\r\n---\r\nBody\r\n")); !ok || string(body) != "Body\r\n" {
		t.Errorf("CRLF: %q %v", body, ok)
	}
}
