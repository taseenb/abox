package picker

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ui"
)

// View is the view's screen; nothing once it is left (the writes' lines follow).
func (m *Model) View() tea.View {
	if m.done || m.left || m.cancelled {
		return tea.NewView("")
	}
	return tea.NewView(m.Screen())
}

// Screen: the header, the roles table, the lower pane (the search, the variant, the summary or the quit question) and
// the keys, at the terminal's width; the help drawn over it.
func (m *Model) Screen() string {
	w := m.width
	lines := append([]string{m.header(w)}, strings.Split(m.roles.View(w), "\n")...)
	lines = append(lines, m.lower(w)...)
	lines = append(lines, "", ui.Hints(w, m.paint, m.hints()...))
	screen := strings.Join(lines, "\n")
	if m.help {
		screen = ui.Overlay(screen, m.helpBox().View(w), w)
	}
	return screen
}

func (m *Model) header(w int) string {
	left := m.paint.Bold("abox models")
	for _, part := range []string{m.o.Box, m.o.Harness} {
		if part != "" {
			left += m.paint.Muted(" · " + part)
		}
	}
	right := ""
	if n := len(m.staged); n > 0 {
		right = m.paint.Accent(fmt.Sprintf("%d unsaved", n))
	}
	return ui.Spread(left, right, w)
}

// setRoles: each role's row as it will be once saved: its model, variant, price and key; none set, "= default" (the
// default itself: none).
func (m *Model) setRoles() {
	rows := make([][]string, len(m.o.Roles))
	for i := range m.o.Roles {
		r := m.now(i)
		if r.Current == "" {
			rows[i] = []string{r.Name, m.unset(r)}
			continue
		}
		_, _, variant, _ := box.ParseModelRef(r.Current)
		rows[i] = []string{r.Name, box.StripVariant(r.Current), variant, m.priceCell(r.Price), m.keyCell(r.Key)}
	}
	m.roles.SetRows(rows)
}

// unset: a role with no model of its own runs on the default; the default with none has none.
func (m *Model) unset(r Role) string {
	if r.Clear {
		return m.paint.Muted("= default")
	}
	return m.paint.Status("warn", "none")
}

func (m *Model) priceCell(s string) string {
	if s == "no price" {
		return m.paint.Muted(s)
	}
	return s
}

func (m *Model) keyCell(s string) string {
	if s == "no key" {
		return m.paint.Status("warn", s)
	}
	return s
}

// lower: the pane under the roles table, apart from it by a rule.
func (m *Model) lower(w int) []string {
	var out []string
	switch m.pane {
	case paneRoles:
		if m.note != "" {
			return []string{"", ui.Cut(m.paint.Status("warn", "! "+m.note), w)}
		}
		return nil
	case paneSearch:
		status := ""
		if m.asking {
			status = m.paint.Accent(ui.SpinnerFrame(m.frame)) + " " + m.paint.Muted("searching")
		}
		room := w
		if status != "" {
			room = w - len("x searching") - 2 // the spinner is one cell
		}
		out = append([]string{ui.Spread(m.input.View(room), status, w)}, strings.Split(m.results.View(w), "\n")...)
		if m.failed {
			out = append(out, ui.Cut(m.paint.Status("warn", "! nothing was chosen, because the search failed. Press enter to search again"), w))
		}
	case paneVariant:
		out = strings.Split(m.radio.View(w), "\n")
	case paneSummary:
		out = m.summary(w)
	case paneConfirm:
		out = strings.Split(m.confirm.View(w), "\n")
	}
	return append([]string{ui.Rule(w, m.paint)}, out...)
}

// summary: the staged changes, each role's model before and after.
func (m *Model) summary(w int) []string {
	n := len(m.staged)
	if n == 0 {
		return []string{ui.Cut(m.paint.Muted("Nothing to save: no role has changed."), w)}
	}
	t := ui.Table{Columns: []ui.Column{{Title: "ROLE"}, {Title: "WAS", Flex: true}, {Title: "NOW", Flex: true}}, Indent: "  "}
	for i, r := range m.o.Roles {
		if _, ok := m.staged[r.Name]; ok {
			t.Row(r.Name, m.words(r), m.words(m.now(i)))
		}
	}
	return append([]string{ui.Cut(m.paint.Bold("Save "+changes(n)), w)}, t.Lines(w, m.paint)...)
}

func (m *Model) words(r Role) string {
	if r.Current == "" {
		return m.unset(r)
	}
	return r.Current
}

func (m *Model) hints() []ui.Hint {
	if m.help {
		return []ui.Hint{{Keys: "any key", Action: "close"}}
	}
	switch m.pane {
	case paneSearch:
		return []ui.Hint{{Keys: "↑↓", Action: "move"}, {Keys: "enter", Action: "choose"}, {Keys: "esc", Action: "roles"},
			{Keys: "ctrl+c", Action: "quit"}}
	case paneVariant:
		return []ui.Hint{{Keys: "↑↓", Action: "move"}, {Keys: "enter", Action: "choose"}, {Keys: "esc", Action: "results"}}
	case paneSummary:
		if len(m.staged) == 0 {
			return []ui.Hint{{Keys: "enter", Action: "leave"}, {Keys: "esc", Action: "back"}}
		}
		return []ui.Hint{{Keys: "enter", Action: "save"}, {Keys: "esc", Action: "back"}, {Keys: "q", Action: "quit"}}
	case paneConfirm:
		return []ui.Hint{{Keys: "y", Action: "discard"}, {Keys: "n", Action: "keep editing"}, {Keys: "←→", Action: "choose"},
			{Keys: "enter", Action: "answer"}}
	}
	return []ui.Hint{{Keys: "↑↓", Action: "move"}, {Keys: "enter", Action: "search"}, {Keys: "c", Action: "clear"},
		{Keys: "s", Action: "save"}, {Keys: "q", Action: "quit"}, {Keys: "?", Action: "help"}}
}

func (m *Model) helpBox() *ui.Help {
	return &ui.Help{Title: "Keys", Paint: m.paint, Keys: []ui.Hint{
		{Keys: "↑↓", Action: "move between the roles, or the models"},
		{Keys: "enter", Action: "search the role's model, choose one"},
		{Keys: "type", Action: "search by name, alias or provider"},
		{Keys: "c", Action: "clear: small none, abox or a role the default"},
		{Keys: "s", Action: "review the changes and save them"},
		{Keys: "esc", Action: "back to the roles"},
		{Keys: "q", Action: "quit (asks when changes are unsaved)"},
		{Keys: "ctrl+c", Action: "quit from anywhere"},
	}}
}
