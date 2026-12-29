package box

// The prompts an admin may override: their defaults, placeholders and check. A run template's override is the whole
// template; an agent's is the body under abox's front matter.

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/secret"
)

const (
	PromptRun   = "run"
	PromptAgent = "agent"
)

const (
	PromptFileLimit    = 64 << 10
	PromptEntriesLimit = 32
	PromptTotalLimit   = 1 << 20
)

type Prompt struct {
	Name    string
	Kind    string
	Default string
	// Placeholders are a run template's `{{NAME}}`s; Required are those without which the agent does not see its task.
	Placeholders []string
	Required     []string
	Description  string
}

var Prompts = []Prompt{
	{Name: "run/triage", Kind: PromptRun, Default: "config/prompts/triage.md",
		Placeholders: []string{"REPO", "ISSUE_JSON", "PROJECT_AGENTS_MD", "MAINTAINER_INSTRUCTION", "PROTECTED", "PROJECT", "DECISIONS", "MAX_ROUNDS", "PLAN_MODE"}, Required: []string{"ISSUE_JSON"},
		Description: "the triage run's task: read the issue, answer with a JSON verdict"},
	{Name: "run/build", Kind: PromptRun, Default: "config/prompts/build.md",
		Placeholders: []string{"REPO", "BRANCH", "BASE", "ISSUE_JSON", "TRIAGE_JSON", "MAINTAINER_INSTRUCTION", "SETUP", "TESTS", "SLOT", "TEAM", "CHANGE_WORD", "PROTECTED", "PROJECT"},
		Required:     []string{"ISSUE_JSON"},
		Description:  "the build run's task for the lead: implement the issue on its branch"},
	{Name: "run/correct", Kind: PromptRun, Default: "config/prompts/correct.md",
		Placeholders: []string{"REPO", "BRANCH", "BASE", "CHANGE", "CHANGE_WORD", "ISSUE_JSON", "CHANGE_DIFF", "FEEDBACK", "SETUP", "TESTS", "SLOT", "TEAM", "PROTECTED", "PROJECT"},
		Required:     []string{"ISSUE_JSON", "FEEDBACK"},
		Description:  "the correction run's task for the lead: act on the maintainers' feedback on a change"},
	{Name: "agent/lead", Kind: PromptAgent, Default: "config/roles/lead.md",
		Description: "the lead agent: plans, delegates to builders, asks for reviews"},
	{Name: "agent/builder", Kind: PromptAgent, Default: "config/roles/builder.md",
		Description: "the builder agent: implements one part of the plan"},
	{Name: "agent/reviewer", Kind: PromptAgent, Default: "config/roles/reviewer.md",
		Description: "the reviewer agent: reviews the change before it is delivered"},
	{Name: "agent/triage", Kind: PromptAgent, Default: "config/roles/triage.md",
		Description: "the triage agent: reads an issue, never runs or edits anything"},
}

var PlaceholderWords = map[string]string{
	"REPO":                   "the repository's name",
	"ISSUE_JSON":             "the issue",
	"MAINTAINER_INSTRUCTION": "the maintainer's instruction",
	"PROJECT_AGENTS_MD":      "the project's AGENTS.md",
	"BRANCH":                 "the run's branch",
	"BASE":                   "the base branch",
	"TRIAGE_JSON":            "the triage's plan",
	"SETUP":                  "the repository's setup commands",
	"TESTS":                  "the run's test commands",
	"SLOT":                   "the run's slot",
	"TEAM":                   "the team's size",
	"CHANGE":                 "the change's short ref",
	"CHANGE_WORD":            "the repo host's word for a change",
	"CHANGE_DIFF":            "the change's diff",
	"PROTECTED":              "the CI and ownership files abox never changes",
	"FEEDBACK":               "the maintainers' feedback",
	"PROJECT":                "the project's section, empty for a repository outside a project",
	"DECISIONS":              "the people's answers to the task's questions",
	"MAX_ROUNDS":             "the question rounds a task may ask (limits.max_question_rounds)",
	"PLAN_MODE":              "the line that says the task plans first, empty otherwise",
}

// PrependedPlaceholders may be missing from a template: the runner puts their value before the prompt instead (a project
// task's section). Neither the default nor an override needs one, and an override without one warns of nothing.
var PrependedPlaceholders = map[string]bool{"PROJECT": true}

func PromptByName(name string) (Prompt, bool) {
	for _, p := range Prompts {
		if p.Name == name {
			return p, true
		}
	}
	return Prompt{}, false
}

func promptNames(kind string) string {
	var out []string
	for _, p := range Prompts {
		if p.Kind == kind {
			out = append(out, p.Name)
		}
	}
	return strings.Join(out, ", ")
}

type PromptSet struct {
	Overrides map[string][]byte
	Bases     map[string][]byte
}

// The states of a prompt: the default, the admin's against the current default, against another, or with no base.
const (
	PromptStateDefault = "default"
	PromptStateYours   = "yours"
	PromptStateChanged = "yours, default changed"
	PromptStateUnknown = "yours, base unknown"
)

func PromptState(has, hasBase bool, base, def []byte) string {
	switch {
	case !has:
		return PromptStateDefault
	case !hasBase:
		return PromptStateUnknown
	case bytes.Equal(base, def):
		return PromptStateYours
	}
	return PromptStateChanged
}

type OverrideState struct{ Name, State string }

func OverrideStates(set *PromptSet, defaults map[string][]byte) []OverrideState {
	var out []OverrideState
	for _, p := range Prompts {
		if _, has := set.Overrides[p.Name]; !has {
			continue
		}
		base, hasBase := set.Bases[p.Name]
		out = append(out, OverrideState{p.Name, PromptState(true, hasBase, base, defaults[p.Name])})
	}
	return out
}

const promptLayout = "is not part of the layout. Use run/NAME.md or agent/NAME.md (base/ belongs to abox)"

// CheckPrompts: problems name file and line, never a matched value; warnings are placeholders the override lacks.
func CheckPrompts(root string, entries []TreeEntry, defaults map[string][]byte) (set *PromptSet, problems, warnings []string) {
	c := &promptCheck{root: root, set: &PromptSet{Overrides: map[string][]byte{}, Bases: map[string][]byte{}}}
	for _, e := range entries {
		switch e.Kind {
		case EntryDir:
			switch e.Path {
			case "run", "agent", "base", "base/run", "base/agent":
			default:
				c.add(e.Path, promptLayout)
			}
		case EntryFile:
			c.file(e, defaults)
		default:
			c.add(e.Path, "only plain files and directories are allowed. A link, a device or a second name of a file is refused")
		}
	}
	if c.problems != nil {
		return nil, c.problems, nil
	}
	return c.set, nil, c.warnings
}

type promptCheck struct {
	root               string
	set                *PromptSet
	problems, warnings []string
}

func (c *promptCheck) add(p, message string) {
	c.problems = append(c.problems, path.Join(c.root, p)+": "+message)
}

func (c *promptCheck) addLine(p string, line int, message string) {
	c.add(p, fmt.Sprintf("line %d: %s", line, message))
}

func (c *promptCheck) file(e TreeEntry, defaults map[string][]byte) {
	rel, base := e.Path, false
	if r, ok := strings.CutPrefix(rel, "base/"); ok {
		rel, base = r, true
	}
	kind, file, ok := strings.Cut(rel, "/")
	name, md := strings.CutSuffix(file, ".md")
	if !ok || (kind != PromptRun && kind != PromptAgent) || !md || strings.Contains(file, "/") {
		c.add(e.Path, promptLayout)
		return
	}
	p, known := PromptByName(kind + "/" + name)
	if !known {
		article := "a"
		if kind == PromptAgent {
			article = "an"
		}
		c.add(e.Path, fmt.Sprintf("%s is not %s %s prompt (%s)", name, article, kind, promptNames(kind)))
		return
	}
	data := e.Data
	switch {
	case bytes.IndexByte(data, 0) >= 0:
		c.add(e.Path, "contains a NUL byte: a prompt is text")
		return
	case !utf8.Valid(data):
		c.add(e.Path, "is not UTF-8 text")
		return
	case len(data) > PromptFileLimit:
		c.add(e.Path, fmt.Sprintf("larger than %d KiB", PromptFileLimit>>10))
		return
	}
	if line := secret.SecretLine(string(data)); line > 0 {
		c.addLine(e.Path, line, "looks like a credential: keep secrets out of prompts")
		return
	}
	if base {
		c.set.Bases[p.Name] = data
		return
	}
	if strings.TrimSpace(string(data)) == "" {
		c.add(e.Path, fmt.Sprintf("is empty. Run sudo abox prompts reset %s to use abox's default", p.Name))
		return
	}
	if p.Kind == PromptAgent {
		if line := frontMatterLine(data); line > 0 {
			c.addLine(e.Path, line, "opens with front matter (---). An override holds only the agent's body, and abox keeps the front matter")
			return
		}
	} else if !c.template(e.Path, p, data, defaults[p.Name]) {
		return
	}
	c.set.Overrides[p.Name] = data
}

var placeholderLike = regexp.MustCompile(`\{\{\s*([A-Za-z_][A-Za-z0-9_]*)\s*\}\}`)

func (c *promptCheck) template(rel string, p Prompt, data, def []byte) bool {
	own := map[string]bool{}
	for _, n := range p.Placeholders {
		own[n] = true
	}
	text := string(data)
	used := map[string]bool{}
	ok := true
	for _, m := range placeholderLike.FindAllStringSubmatchIndex(text, -1) {
		whole, word := text[m[0]:m[1]], text[m[2]:m[3]]
		line := strings.Count(text[:m[0]], "\n") + 1
		switch {
		case whole == "{{"+word+"}}" && own[word]:
			used[word] = true
		case own[strings.ToUpper(word)]:
			c.addLine(rel, line, fmt.Sprintf("%s is not a placeholder: write {{%s}}", whole, strings.ToUpper(word)))
			ok = false
		default:
			names := append([]string(nil), p.Placeholders...)
			sort.Strings(names)
			c.addLine(rel, line, fmt.Sprintf("%s is not a placeholder of %s (%s)", whole, p.Name, strings.Join(names, ", ")))
			ok = false
		}
	}
	for _, r := range p.Required {
		if !used[r] {
			c.add(rel, fmt.Sprintf("needs {{%s}} (%s): without it the agent does not see its task", r, PlaceholderWords[r]))
			ok = false
		}
	}
	if !ok {
		return false
	}
	names := append([]string(nil), p.Placeholders...)
	sort.Strings(names)
	for _, n := range names {
		if !used[n] && !PrependedPlaceholders[n] && bytes.Contains(def, []byte("{{"+n+"}}")) {
			c.warnings = append(c.warnings, fmt.Sprintf("%s: the agent will no longer see %s: {{%s}}", p.Name, PlaceholderWords[n], n))
		}
	}
	return true
}

func frontMatterLine(data []byte) int {
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, " \t\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if line == "---" {
			return i + 1
		}
		return 0
	}
	return 0
}

func SplitFrontMatter(file []byte) (front, body []byte, ok bool) {
	rest := file
	first, after, found := bytes.Cut(rest, []byte("\n"))
	if !found || string(bytes.TrimRight(first, " \t\r")) != "---" {
		return nil, nil, false
	}
	at := len(first) + 1
	rest = after
	for len(rest) > 0 {
		line, next, more := bytes.Cut(rest, []byte("\n"))
		end := at + len(line)
		if more {
			end++
		}
		if string(bytes.TrimRight(line, " \t\r")) == "---" {
			return file[:end], file[end:], true
		}
		at, rest = end, next
		if !more {
			break
		}
	}
	return nil, nil, false
}
