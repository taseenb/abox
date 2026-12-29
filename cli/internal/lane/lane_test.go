package lane

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ui"
)

func run(phase, step string, agents ...string) box.RunStatus {
	r := box.RunStatus{Phase: phase, Step: step}
	for _, a := range agents {
		r.Agents = append(r.Agents, box.AgentStatus{Agent: a, State: "active"})
	}
	return r
}

// Where a run stands is one rule in two languages: brand/atlas-live.test.mjs reads the same cases.
func TestARunStandsWhereTheBrandSays(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "brand", "atlas", "standing.test.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name string
		Run  struct {
			Phase, Step, Waiting string
			Agents               [][2]string
		}
		At     int
		Agents []string
		Held   bool
		Words  string
	}
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) < 10 {
		t.Fatalf("%d cases: %v", len(cases), err)
	}
	for _, c := range cases {
		r := box.RunStatus{Phase: c.Run.Phase, Step: c.Run.Step}
		if c.Run.Waiting != "" {
			r.Waiting = &box.RunWaiting{Reason: c.Run.Waiting}
		}
		for _, a := range c.Run.Agents {
			r.Agents = append(r.Agents, box.AgentStatus{Agent: a[0], State: a[1]})
		}
		l := Of(r)
		if l.At != c.At || l.Held != c.Held || l.Words != c.Words || !slices.Equal(l.Agents, c.Agents) {
			t.Errorf("%s: %+v, want %+v", c.Name, l, c)
		}
	}
}

func TestTheRow(t *testing.T) {
	t.Parallel()
	colours := ui.Paint{Level: ui.Level24, Theme: ui.Theme("dark")}
	held := run("waiting", "")
	for _, c := range []struct {
		name                  string
		lane                  Lane
		signs, letters, ascii string
	}{
		{"a builder at work", Of(run("building", "", "lead", "builder")), "■ ── ■ ── ▣ ── □ ┃ ○", "t ── l ── B ── r ┃ ○", "t -- l -- B -- r | o"},
		{"agentd's step", Of(run("delivering", "verifying")), "■ ── ■ ── ■ ── ■ ┃ ○", "t ── l ── b ── r ┃ ○", "t -- l -- b -- r | o"},
		{"a plan stops at the lead", Of(run("planning", "", "lead")), "■ ── ▣ ┃ ○", "t ── L ┃ ○", "t -- L | o"},
		{"a plan's delivery", Of(box.RunStatus{Phase: "delivering", Step: "verifying", Plan: true}), "■ ── ■ ┃ ○", "t ── l ┃ ○", "t -- l | o"},
		{"a question stops at the explorer", Question(), "▣", "E", "E"},
		{"a hold", Of(held), "■ ── ▣ ── □ ── □ ┃ ○", "t ── L ── b ── r ┃ ○", "t -- L -- b -- r | o"},
	} {
		if got := ansi.Strip(c.lane.Row(colours)); got != c.signs {
			t.Errorf("%s: %q, want %q", c.name, got, c.signs)
		}
		if got := c.lane.Row(ui.Paint{Plain: true}); got != c.letters {
			t.Errorf("%s, no colours: %q, want %q", c.name, got, c.letters)
		}
		if got := ansi.Strip(c.lane.Row(ui.Paint{Level: ui.Level24, Theme: colours.Theme, ASCII: true})); got != c.ascii {
			t.Errorf("%s, ASCII: %q, want %q", c.name, got, c.ascii)
		}
	}
}

// The one colour of a row is the agent's at work: none for the lead that waits, at the wall, on a hold, for the explorer.
func TestColourIsForTheAgentAtWork(t *testing.T) {
	t.Parallel()
	p := ui.Paint{Level: ui.Level24, Theme: ui.Theme("dark")}
	held := run("building", "", "builder")
	held.Waiting = &box.RunWaiting{Reason: "for budget"}
	for _, c := range []struct {
		name string
		lane Lane
		want string
	}{
		{"a builder", Of(run("building", "", "lead", "builder")), "builder"},
		{"triage", Of(run("triaging", "", "triage")), "triage"},
		{"agentd", Of(run("delivering", "verifying", "lead")), ""},
		{"no agent yet", Of(run("building", "")), ""},
		{"a hold", Of(held), ""},
		{"a question", Question(), ""},
	} {
		row := c.lane.Row(p)
		for _, role := range stations {
			sign := p.Fg(p.Theme.Agents[role], "▣")
			if strings.Contains(row, sign) != (role == c.want) || strings.Contains(row, strings.TrimSuffix(sign, "▣\x1b[m")) != (role == c.want) {
				t.Errorf("%s: the %s's colour: %q", c.name, role, row)
			}
		}
	}
}

func rows(width int, runs []box.RunStatus) []string {
	return Rows{Paint: ui.Paint{Plain: true}, Width: width, Thread: func(r box.RunStatus) string { return r.Thread }}.Lines(runs)
}

// A narrow terminal loses the cost, then the project, then the words; the thread is cut last and the lane never.
func TestANarrowTerminalDropsColumnsInOrder(t *testing.T) {
	t.Parallel()
	r := run("building", "", "builder")
	r.Thread, r.Project, r.CostUSD, r.ReviewRounds = "acme/web#142", "shop", "0.42", "1"
	const strip = "t ── l ── B ── r ┃ ○"
	for _, c := range []struct {
		width int
		want  string
	}{
		{80, "acme/web#142  shop  " + strip + "  builder · round 1  $0.42"},
		{63, "acme/web#142  shop  " + strip + "  builder · round 1"},
		{54, "acme/web#142  " + strip + "  builder · round 1"},
		{40, "acme/web#142  " + strip},
		{30, "acme/we…  " + strip},
	} {
		if got := rows(c.width, []box.RunStatus{r}); len(got) != 1 || got[0] != c.want {
			t.Errorf("%d columns: %q, want %q", c.width, got, c.want)
		}
	}
	r.Project = ""
	if got := rows(80, []box.RunStatus{r}); len(got) != 1 || strings.Contains(got[0], "   ") {
		t.Errorf("no project: %q", got)
	}
}

// What agentd read from a thread cannot write to the terminal.
func TestTheWordsAreOneSafeLine(t *testing.T) {
	t.Parallel()
	r := run("waiting", "")
	r.Waiting = &box.RunWaiting{Reason: "a\x1b]0;x\x07 b\nc"}
	if words := Of(r).Caption(); strings.ContainsAny(words, "\x1b\x07\n") {
		t.Errorf("%q", words)
	}
}
