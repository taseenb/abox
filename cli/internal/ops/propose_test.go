package ops

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// proposed: the proposals of an answer asked on the box itself (no client's name for it).
func proposed(t *testing.T, text string) []Proposal {
	t.Helper()
	return Proposals(text, "")
}

func argsOf(t *testing.T, p Proposal) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(p.Args, &m); err != nil {
		t.Fatalf("%s: args %s: %v", p.Command, p.Args, err)
	}
	return m
}

func TestAnAnswersCommandBlockIsAProposal(t *testing.T) {
	t.Parallel()
	got := proposed(t, "Runs use Claude Code. To make OpenCode theirs:\n\n```sh\n"+
		"sudo abox harness default opencode\n```\n\nIt asks first.")
	if len(got) != 1 {
		t.Fatalf("proposals %+v, want one", got)
	}
	p := got[0]
	if p.Kind != "harness" || p.Op != "harness.default" || p.Command != "abox harness default opencode" {
		t.Fatalf("proposal %+v", p)
	}
	if a := argsOf(t, p); len(a) != 1 || a["id"] != "opencode" {
		t.Fatalf("args %s, want the id alone", p.Args)
	}
	if p.Summary == "" {
		t.Fatal("a proposal says what it does")
	}
}

// block: an answer with one fenced block of the given lines.
func block(lines ...string) string {
	return "Here is how.\n\n```bash\n" + strings.Join(lines, "\n") + "\n```\n"
}

func TestEachProposalsArgsAreItsOperationsArguments(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		line, kind, op, command string
		args                    map[string]any
	}{
		{"abox ext add hindsight", "extension", "ext.add", "abox ext add hindsight", map[string]any{"id": "hindsight"}},
		{"abox ext add opencode --model deepseek/deepseek-flash", "extension", "ext.add",
			"abox ext add opencode --model deepseek/deepseek-flash", map[string]any{"id": "opencode", "model": "deepseek/deepseek-flash"}},
		{"sudo abox model set default deepseek/deepseek-flash", "model", "model.set", "abox model set default deepseek/deepseek-flash",
			map[string]any{"target": "default", "ref": "deepseek/deepseek-flash"}},
		{"abox model set --harness opencode --role lead acme/pro#high", "model", "model.set",
			"abox model set --role lead --harness opencode acme/pro#high",
			map[string]any{"target": "role", "role": "lead", "harness": "opencode", "ref": "acme/pro#high"}},
		{"abox model set small --clear", "model", "model.set", "abox model set small --clear", map[string]any{"target": "small", "clear": true}},
		{"abox harness default claude-code", "harness", "harness.default", "abox harness default claude-code", map[string]any{"id": "claude-code"}},
		{`abox repos add acme/api --base dev --setup "npm ci" --test 'npm test'`, "repository", "repos.add",
			"abox repos add acme/api --base dev --setup 'npm ci' --test 'npm test'",
			map[string]any{"slug": "acme/api", "base": "dev", "setup": []any{"npm ci"}, "test": []any{"npm test"}}},
	} {
		got := proposed(t, block(c.line))
		if len(got) != 1 {
			t.Errorf("%s: proposals %+v, want one", c.line, got)
			continue
		}
		p := got[0]
		if p.Kind != c.kind || p.Op != c.op || p.Command != c.command {
			t.Errorf("%s: proposal %+v", c.line, p)
		}
		if a := argsOf(t, p); !reflect.DeepEqual(a, c.args) {
			t.Errorf("%s: args %s, want %v", c.line, p.Args, c.args)
		}
		if _, err := Must(p.Op).Decode(p.Args); err != nil {
			t.Errorf("%s: %s does not take %s: %v", c.line, p.Op, p.Args, err)
		}
	}
}

func TestABlockThatIsNotOnePlainListedCommandProposesNothing(t *testing.T) {
	t.Parallel()
	for _, lines := range [][]string{
		// a step, a digest or a consent, and the flags no proposal carries
		{"abox ext add hindsight --yes"},
		{"abox ext add hindsight --allow-root-equivalent"},
		{"abox ext add --from https://example.com/x.git --digest sha256:00"},
		{"abox ext add hindsight --set ports.ui=9998"},
		{"abox ext add hindsight --json"},
		{"abox harness default opencode --yes"},
		{"abox model set default acme/x --secret-file key.txt"},
		{"abox model set default acme/x --no-test"},
		{"abox repos add acme/api --env-file .env --plain MODE"},
		{"abox repos add acme/api --yes"},
		// not a listed command
		{"abox limits set max_parallel_runs=2"},
		{"abox config edit"},
		{"abox ext remove hindsight"},
		{"abox skills add ./notes"},
		{"abox doctor"},
		{"git push"},
		// the shell's operators and expansions
		{"abox ext add hindsight && abox doctor"},
		{"abox ext add hindsight; rm -rf /"},
		{"abox ext add $(cat id)"},
		{"abox ext add `cat id`"},
		{"abox repos add acme/api --test \"make $TARGET\""},
		{"abox repos add acme/api --setup $HOME/setup.sh"},
		{"abox ext add hindsight | tee log"},
		{"abox ext add hindsight > out"},
		{"abox ext add hind\\", "sight"},
		// two commands, or words that do not fit the verb
		{"abox ext add hindsight", "abox ext add mise"},
		{"abox harness default"},
		{"abox harness default nosuch"},
		{"abox ext add Hindsight"},
		{"abox repos add api"},
		{"abox model set default"},
		{"abox model set default acme/x --clear"},
		{"abox model set --role chef acme/x"},
		{"abox -b prod ext add hindsight"},
		{"abox --box=prod ext add hindsight"},
		{"abox ext add opencode --model nope"},
	} {
		if got := proposed(t, block(lines...)); len(got) != 0 {
			t.Errorf("%q: proposals %+v, want none", lines, got)
		}
	}
}

func TestACommandsBoxIsReadOnlyWhenItNamesTheBoxAsked(t *testing.T) {
	t.Parallel()
	text := block("abox -b lab ext add hindsight")
	if got := Proposals(text, "lab"); len(got) != 1 || got[0].Command != "abox ext add hindsight" {
		t.Fatalf("asked of lab: %+v", got)
	}
	for _, box := range []string{"prod", ""} {
		if got := Proposals(text, box); len(got) != 0 {
			t.Errorf("asked of %q: %+v, want none", box, got)
		}
	}
	if got := Proposals(block("abox --box=lab harness default opencode"), "lab"); len(got) != 1 {
		t.Errorf("--box=lab: %+v", got)
	}
	if got := Proposals(block("abox --box=prod harness default opencode"), "lab"); len(got) != 0 {
		t.Errorf("--box=prod asked of lab: %+v", got)
	}
}

func TestTheBlocksAreReadInOrderAtMostThreeEachOnce(t *testing.T) {
	t.Parallel()
	text := "First:\n\n```\n# add it\n$ sudo abox ext add hindsight\n```\n\n" +
		"1. Then:\n\n   ```sh\n   abox harness default opencode\n   ```\n\n" +
		"Again:\n\n~~~\nabox ext add hindsight\n~~~\n\n" +
		"```text\nabox ext add mise\n```\n\n" +
		"```sh\nabox ext add docker\n```\n\n" +
		"```sh\nabox ext add github\n"
	var got []string
	for _, p := range proposed(t, text) {
		got = append(got, p.Command)
	}
	want := []string{"abox ext add hindsight", "abox harness default opencode", "abox ext add mise"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("commands %q, want %q", got, want)
	}
	if got := proposed(t, "```sh\nabox ext add github\n"); len(got) != 0 {
		t.Errorf("an unclosed block: %+v", got)
	}
	if got := proposed(t, "Run `abox ext add github` to add it."); len(got) != 0 {
		t.Errorf("an inline span: %+v", got)
	}
}

const draftedSkill = "---\nname: deploy-notes\ndescription: Write the deploy notes for a release.\n---\n\n# Deploy notes\n\nList each change.\n"

func TestASkillsWholeSkillMDIsAProposal(t *testing.T) {
	t.Parallel()
	got := proposed(t, "Save this as a skill:\n\n```markdown\n"+draftedSkill+"```\n")
	if len(got) != 1 {
		t.Fatalf("proposals %+v, want one", got)
	}
	p := got[0]
	if p.Kind != "skill" || p.Op != "skills.write" || p.Command != "abox skills add deploy-notes" ||
		!strings.Contains(p.Summary, "deploy-notes") {
		t.Fatalf("proposal %+v", p)
	}
	args, err := Must(p.Op).Decode(p.Args)
	if err != nil {
		t.Fatalf("skills.write does not take %s: %v", p.Args, err)
	}
	w := args.(SkillsWriteArgs)
	if len(w.Put) != 1 || w.Put[0].Name != "deploy-notes" || w.Put[0].Source != ProposalSource ||
		string(w.Put[0].Files["SKILL.md"]) != draftedSkill || len(w.Remove) != 0 || w.Digest != "" {
		t.Fatalf("args %+v", w)
	}
	for _, bad := range []string{
		strings.Replace(draftedSkill, "name: deploy-notes", "name: Deploy Notes", 1),
		strings.Replace(draftedSkill, "description: Write the deploy notes for a release.\n", "", 1),
		strings.Replace(draftedSkill, "---\n\n# Deploy", "\n# Deploy", 1),
	} {
		if got := proposed(t, "```\n"+bad+"```\n"); len(got) != 0 {
			t.Errorf("%q: proposals %+v, want none", bad, got)
		}
	}
}
