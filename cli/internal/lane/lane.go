// Package lane draws a run as the brand does, as a row of text: a station for each role, agentd's own step at the wall,
// and the draft pull request outside it ("■ ── ■ ── ▣ ── □ ┃ ○"). It shows only what agentd publishes. Where a run
// stands is brand/atlas/adapt.ts's rule: brand/atlas/standing.test.json holds the cases both must answer.
package lane

import (
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/look"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

const (
	// Wall is where the code stands during agentd's own step: past the last station.
	Wall = 4
	// width is a row's cells: the stations, then the wall and the pull request.
	width = 20
	// MinColumns: a command prints its rows only on a terminal this wide.
	MinColumns = 80
	wordsMax   = 34
)

const (
	explorer  = "explorer"
	planning  = "planning"
	waiting   = "waiting"
	verifying = "verifying"
)

var (
	stations = look.AgentRoles[:Wall]
	// agentd's words for a run: its phases (runner/src/state.ts, RunPhase) and its steps (StepStage). verifying has no
	// station: it is also the step of a session's change, so the phase says whether the code is at the wall.
	phaseStation = map[string]int{"triaging": 0, planning: 1, "building": 1, "correcting": 1, "delivering": Wall, waiting: 1}
	stepStation  = map[string]int{"starting building": 1, "starting correcting": 1, "delivering": Wall}
)

// stationOf is an agent's station, by its role or its name (-1: none). The explorer answers at the triager's.
func stationOf(agent string) (int, string) {
	if agent == explorer {
		return 0, explorer
	}
	for i, role := range stations {
		if agent == role || agent == look.RoleName(role) {
			return i, role
		}
	}
	return -1, ""
}

// Lane is where a run stands.
type Lane struct {
	// At is the station of the code, or Wall.
	At int
	// Last is the last station the run goes to: a plan stops at the lead, a question at the explorer.
	Last int
	// Agents are the roles at work at At.
	Agents []string
	Held   bool
	Rounds string
	Words  string
}

// Of is run's lane. An agent that waits for another (the lead, for its builder) is not at work: the farthest station
// with an active agent is where the code is.
func Of(run box.RunStatus) Lane {
	reason := ""
	if run.Waiting != nil {
		reason = render.Line(run.Waiting.Reason)
	}
	l := Lane{Last: Wall - 1, Held: run.Phase == waiting || reason != ""}
	farthest := -1
	for _, a := range run.Agents {
		if at, _ := stationOf(a.Agent); a.State == "active" {
			farthest = max(farthest, at)
		}
	}
	phase, phased := phaseStation[run.Phase]
	step, stepped := stepStation[run.Step]
	switch {
	case l.Held:
		l.At = max(farthest, phase)
	case step == Wall || phase == Wall:
		l.At = Wall
	case farthest >= 0:
		l.At = farthest
	case stepped:
		l.At = step
	case phased:
		l.At = phase
	}
	for _, a := range run.Agents {
		if at, role := stationOf(a.Agent); role != "" && a.State == "active" && at == l.At {
			l.Agents = append(l.Agents, role)
		}
	}
	switch {
	case l.first() == explorer:
		l.Last = 0
	case run.Phase == planning || run.Plan:
		l.Last = 1
	}
	if n := run.ReviewRounds.String(); n != "" && n != "0" {
		l.Rounds = render.Line(n)
	}
	switch {
	case l.Held && reason != "":
		l.Words = "waits: " + reason
	case l.Held:
		l.Words = "waits"
	case l.At == Wall:
		l.Words = "agentd · delivers"
		if run.Step == verifying {
			l.Words = "agentd · verifies"
		}
	case len(l.Agents) > 1:
		l.Words = fmt.Sprintf("%d %ss", len(l.Agents), look.RoleName(l.first()))
	case len(l.Agents) == 1:
		l.Words = look.RoleName(l.first())
	case run.Step != "" && run.Step != verifying:
		l.Words = render.Line(run.Step)
	default:
		l.Words = render.Line(run.Phase)
	}
	return l
}

// Question is the lane of a question the explorer answers, which is never a run in flight.
func Question() Lane {
	return Of(box.RunStatus{Phase: "triaging", Agents: []box.AgentStatus{{Agent: explorer, State: "active"}}})
}

func (l Lane) first() string {
	if len(l.Agents) == 0 {
		return ""
	}
	return l.Agents[0]
}

// Caption is the row's words: who is at work or what agentd does, and the review rounds.
func (l Lane) Caption() string {
	words := l.Words
	if l.Rounds != "" {
		words += " · round " + l.Rounds
	}
	return words
}

// delivers: the run leaves through the wall as a draft pull request (a question's answer is a comment).
func (l Lane) delivers() bool { return l.Last > 0 }

// tone is the colour of the station the code stands at: the agent's at work there, else the ink; a hold is dim.
func (l Lane) tone(t look.Theme) look.OKLCH {
	switch role := l.first(); {
	case l.Held:
		return t.Muted
	case role != "" && role != explorer:
		return t.Agents[role]
	}
	return t.Ink
}

// signs are a row's glyphs, in Unicode and in plain ASCII.
type signs struct{ done, at, next, dash, wall, out string }

func signsOf(p ui.Paint) signs {
	if p.ASCII {
		return signs{dash: "--", wall: "|", out: "o"}
	}
	return signs{done: "■", at: "▣", next: "□", dash: "──", wall: "┃", out: "○"}
}

// Row is the lane as text. With no colours, or in ASCII, a station is its role's letter, upper case where the code
// stands.
func (l Lane) Row(p ui.Paint) string {
	s := signsOf(p)
	letters := p.ASCII || p.Plain || p.Level == ui.LevelNone
	var b strings.Builder
	for i := 0; i <= l.Last; i++ {
		if i > 0 {
			b.WriteString(p.Line(" " + s.dash + " "))
		}
		role := stations[i]
		if i == l.At && l.first() != "" {
			role = l.first()
		}
		letter := strings.ToLower(look.RoleName(role)[:1])
		sign := func(glyph string) string {
			if letters {
				return letter
			}
			return glyph
		}
		switch {
		case i < l.At:
			b.WriteString(p.Muted(sign(s.done)))
		case i == l.At:
			letter = strings.ToUpper(letter)
			b.WriteString(p.Fg(l.tone(p.Theme), sign(s.at)))
		default:
			b.WriteString(p.Line(sign(s.next)))
		}
	}
	if l.delivers() {
		wall := p.Line(s.wall)
		if l.At == Wall && !l.Held {
			wall = p.Bold(p.Accent(s.wall))
		}
		b.WriteString(" " + wall + " " + p.Line(s.out))
	}
	return b.String()
}

// Rows draws the lanes of a box, one line a run. On a narrow terminal the cost goes first, then the project, then the
// words; the thread is cut, and the lane never is.
type Rows struct {
	Paint ui.Paint
	// Width is the terminal's columns.
	Width int
	// Thread names a run as the caller does.
	Thread func(run box.RunStatus) string
}

// Lines is a row for each run.
func (o Rows) Lines(runs []box.RunStatus) []string {
	p := o.Paint
	projects := false
	for _, r := range runs {
		projects = projects || r.Project != ""
	}
	t := ui.Table{Columns: []ui.Column{{Flex: true}}}
	if projects {
		t.Columns = append(t.Columns, ui.Column{Priority: 2})
	}
	t.Columns = append(t.Columns, ui.Column{Min: width}, ui.Column{Priority: 1}, ui.Column{Priority: 3, Right: true})
	for _, r := range runs {
		l := Of(r)
		cost := r.CostUSD.String()
		if cost != "" {
			cost = render.USDString(cost)
		}
		cells := []string{o.Thread(r)}
		if projects {
			cells = append(cells, p.Muted(render.Line(r.Project)))
		}
		t.Row(append(cells, l.Row(p), p.Muted(ui.Cut(l.Caption(), wordsMax)), cost)...)
	}
	return t.Lines(o.Width, p)
}
