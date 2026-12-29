package life

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// askWorld: an install of a new box on a terminal (the fake prompter's answers), from the repository's release tree.
func askWorld(t *testing.T, answers ...string) (*Install, *systest.FakePrompter) {
	t.Helper()
	in, _, _ := installWorld(t)
	in.Src = filepath.Join("..", "..", "..")
	prompt := &systest.FakePrompter{Answers: answers}
	in.Prompt = prompt
	return in, prompt
}

// The install of a new box on a terminal asks which harnesses to run, in their names' order, none chosen for the
// person; with two, which one a run uses when its /abox line names none. The answers become
// --harness ID,ID's: the run's harness first, the others added.
func TestTheInstallAsksWhichHarnesses(t *testing.T) {
	for _, c := range []struct {
		name    string
		answers []string
		want    string // --harness as the answers make it
		asked   int
	}{
		{"Claude alone", []string{"1"}, "claude-code", 1},
		{"OpenCode alone, by its name", []string{"opencode"}, "opencode", 1},
		{"both, the runs on OpenCode", []string{"1,2", "2"}, "opencode,claude-code", 2},
		{"both, the runs on Claude", []string{"2 1", "Claude"}, "claude-code,opencode", 2},
		{"an empty answer, then a wrong one, then one", []string{"", "3", "2"}, "opencode", 3},
		{"both, then a wrong run's harness", []string{"1, 2", "", "1"}, "claude-code,opencode", 3},
		{"both, then both again for the run's harness", []string{"1,2", "1,2", "2"}, "opencode,claude-code", 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			in, prompt := askWorld(t, c.answers...)
			if err := in.askHarnesses(); err != nil {
				t.Fatal(err)
			}
			got := strings.Join(append([]string{in.Opts.Harness}, in.Opts.Harnesses...), ",")
			if got != c.want || len(prompt.Questions) != c.asked {
				t.Fatalf("--harness %s after %d questions %q, want %s after %d", got, len(prompt.Questions), prompt.Questions, c.want, c.asked)
			}
			first := prompt.Questions[0]
			claude, opencode := strings.Index(first, "1. Claude"), strings.Index(first, "2. OpenCode")
			if !strings.HasPrefix(first, "Which harnesses should the box run?\n") || claude < 0 || opencode < claude ||
				!strings.Contains(first, "Anthropic's Claude Code, on an Anthropic API key or your own Claude subscription") ||
				strings.Contains(strings.ToLower(first), "default") {
				t.Errorf("the question:\n%s", first)
			}
			if c.asked > 1 && strings.Contains(c.want, ",") {
				last := prompt.Questions[len(prompt.Questions)-1]
				// in the names' order too, whatever order the first answer named them in
				claude, opencode := strings.Index(last, "1. Claude"), strings.Index(last, "2. OpenCode")
				if !strings.Contains(last, "Which harness should a run use when its /abox line names none?") ||
					claude < 0 || opencode < claude || strings.Contains(strings.ToLower(last), "default") {
					t.Errorf("the run's question:\n%s", last)
				}
			}
			if c.asked > 1 && strings.HasPrefix(c.name, "an empty") && !strings.HasPrefix(prompt.Questions[1], "Choose at least one") {
				t.Errorf("the empty answer was not said: %q", prompt.Questions[1])
			}
			if strings.HasSuffix(c.name, "both again for the run's harness") && !strings.HasPrefix(prompt.Questions[2], "Choose one harness.\n") {
				t.Errorf("two for the run's harness were not said: %q", prompt.Questions[2])
			}
		})
	}
}

// Nothing is asked when --harness names the harness, with no terminal (the fallback), when the box already runs a
// harness (an upgrade, a reinstall) or runs none, or with --non-interactive.
func TestTheInstallAsksNoHarnessWhenItKnows(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(in *Install)
	}{
		{"--harness", func(in *Install) { in.Opts.Harness = "claude-code" }},
		{"--harness none", func(in *Install) { in.Opts.Harness = "none" }},
		{"--non-interactive", func(in *Install) { in.Opts.NonInteractive = true }},
		{"no terminal", func(in *Install) { in.Prompt.(*systest.FakePrompter).Unavailable = true }},
		{"a box with a harness", func(in *Install) {
			if err := os.MkdirAll(filepath.Dir(in.p.ConfigDeployed), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(in.p.ConfigDeployed, []byte(`{"extensions":{"claude-code":{}}}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"a box with no harness", func(in *Install) {
			if err := os.MkdirAll(filepath.Dir(in.p.ConfigDeployed), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(in.p.ConfigDeployed, []byte(`{"extensions":{"github":{}}}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in, prompt := askWorld(t, "1")
			c.set(in)
			before := in.Opts.Harness
			if err := in.askHarnesses(); err != nil || len(prompt.Questions) != 0 || in.Opts.Harness != before {
				t.Fatalf("%v, asked %q, --harness %q", err, prompt.Questions, in.Opts.Harness)
			}
		})
	}
}

// Ctrl-C stops the install; Ctrl-D, or answers that never name a harness, stop it with the way to name one; a terminal
// that went away leaves the fallback.
func TestTheHarnessQuestionsEnds(t *testing.T) {
	in, prompt := askWorld(t)
	prompt.Fail = sys.ErrInterrupted
	if err := in.askHarnesses(); !errors.Is(err, sys.ErrInterrupted) {
		t.Errorf("Ctrl-C: %v", err)
	}
	in, prompt = askWorld(t)
	prompt.Fail = sys.ErrNoInput
	if err := in.askHarnesses(); err == nil || !strings.Contains(err.Error(), "no harness was chosen") || !strings.Contains(err.Error(), "--harness") {
		t.Errorf("Ctrl-D: %v", err)
	}
	in, prompt = askWorld(t, "", "", "", "", "", "")
	if err := in.askHarnesses(); err == nil || !strings.Contains(err.Error(), "no harness was chosen") || len(prompt.Questions) != 5 {
		t.Errorf("five empty answers: %v after %d", err, len(prompt.Questions))
	}
	in, _ = askWorld(t) // no answer left: the fake's terminal is gone
	if err := in.askHarnesses(); err != nil || in.Opts.Harness != "" {
		t.Errorf("no terminal: %v %q", err, in.Opts.Harness)
	}
}

// With no terminal and no --harness, a new box gets install.json's fallback, and the closing says that none was chosen
// and how to add the others; --harness, an answer or the box's own harness say nothing of it.
func TestTheClosingNamesTheFallbackAndTheOthers(t *testing.T) {
	src := filepath.Join("..", "..", "..")
	for _, c := range []struct {
		harness string
		want    string
	}{
		{"", "No harness was chosen, so the install added OpenCode. Add another with sudo abox ext add claude-code\n"},
		{"opencode", ""},
		{"claude-code", ""},
		{"none", ""},
	} {
		in := &Install{S: sys.Session{FS: sys.OSFS{NoSync: true}, Getenv: func(string) string { return "" }}, Src: src,
			Opts: InstallOptions{Harness: c.harness}, p: box.Paths{Root: t.TempDir()}}
		h, err := in.harness()
		if err != nil {
			t.Fatal(err)
		}
		if got := h.chosenFor(); got != c.want {
			t.Errorf("--harness %q: %q, want %q", c.harness, got, c.want)
		}
	}
}

// a harness's name with a space can be typed. The answer splits on commas
// first; a part that is a whole name or id (its spaces aside) is one pick, else it splits on spaces, as numbers or
// one-word names.
func TestANameWithASpaceIsOnePick(t *testing.T) {
	choices := []harnessChoice{{id: "claude-code", name: "Claude Code"}, {id: "opencode", name: "OpenCode"}, {id: "open-x", name: "Open X"}}
	for _, c := range []struct {
		answer, want, why string
	}{
		{"Claude Code", "claude-code", ""},
		{"claude code, opencode", "claude-code,opencode", ""},
		{"Open X,1", "claude-code,open-x", ""},
		{" Open  X ", "open-x", ""},
		{"1 2", "claude-code,opencode", ""},
		{"opencode 3", "opencode,open-x", ""},
		{"Code", "", "Code is not one of the numbers 1 to 3."},
		{"Claude Code 2", "", "Claude is not one of the numbers 1 to 3."},
		{" , ", "", "Choose at least one harness, by its number."},
	} {
		picked, why := pickChoices(c.answer, choices)
		var ids []string
		for _, p := range picked {
			ids = append(ids, p.id)
		}
		if got := strings.Join(ids, ","); got != c.want || why != c.why {
			t.Errorf("%q: %q %q, want %q %q", c.answer, got, why, c.want, c.why)
		}
	}
}
