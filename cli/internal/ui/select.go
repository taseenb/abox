package ui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/taseenb/abox/cli/internal/render"
)

// Item is one of Select's choices: its Name, and a Note shown muted beside it. Also are other names the filter finds
// it by (a project's members); Later, when set, reads the note once the list shows (Note shows until it comes), so a
// slow note holds no row back. Its context ends when the choice does: a note still read then stops.
type Item struct {
	Name  string
	Note  string
	Also  []string
	Later func(ctx context.Context) string
}

// noteRead: item i's note, read by its Later.
type noteRead struct {
	i    int
	note string
}

// Another is a choice's last row, "(another…)", for a name its list does not hold: chosen, the row becomes a text
// input on the same screen (the filter's text in it), and Enter takes the text once Check finds nothing wrong with it
// (said under the row). Note shows beside the row; Label before the text, Placeholder while it is empty.
type Another struct {
	Note        string
	Label       string
	Placeholder string
	Check       func(string) error
}

// anotherName: the Another row's name in the list.
const anotherName = "(another…)"

// Select asks for one of items on t: typing filters the list (the items whose name holds the text, any case;
// Backspace widens it again), ↑/↓ (PgUp/PgDn, Home/End) move, Enter chooses, Esc or Ctrl-C cancels. It returns the
// chosen item's index; ErrNoTerminal when t is not a terminal, ErrCancelled when left. The line that stays is "TITLE
// NAME", so a title names what is chosen ("Which extension?").
func Select(ctx context.Context, t Term, title string, items []Item) (int, error) {
	if len(items) == 0 {
		return -1, fmt.Errorf("%s: nothing to choose from", title)
	}
	i, _, err := choose(ctx, t, title, items, nil)
	return i, err
}

// SelectAnother is Select whose list ends with a's row: the chosen item's index and "", or -1 and the text typed in
// the row (its spaces trimmed). The row stays whatever the filter holds: what the list lacks is typed there.
func SelectAnother(ctx context.Context, t Term, title string, items []Item, a Another) (int, string, error) {
	return choose(ctx, t, title, items, &a)
}

func choose(ctx context.Context, t Term, title string, items []Item, a *Another) (int, string, error) {
	if !t.asks() {
		return -1, "", ErrNoTerminal
	}
	// the notes still read when the choice is made stop with it (none outlives the picker)
	notes, stop := context.WithCancel(ctx)
	defer stop()
	sm := newSelect(title, items, a, t.paint())
	sm.notes = notes
	final, err := run(ctx, t, sm)
	if err != nil {
		return -1, "", err
	}
	m := final.(*selectModel)
	switch {
	case !m.done:
		return -1, "", ErrCancelled
	case m.typing != nil:
		return -1, m.typed(), nil
	}
	return m.chosen(), "", nil
}

// selectRows: the rows a choice shows at most; more scroll, and the filter's line shows from the start.
const selectRows = 10

// selectModel is Select's program: the title, the items the filter keeps as a List (the Another row last), the keys.
type selectModel struct {
	notes           context.Context // the Later notes' context, ended when the choice is made
	title           string
	items           []Item
	another         *Another
	shown           []int // the items the filter keeps, in their order
	filter          TextInput
	typing          *TextInput // the Another row's text, once it is chosen (nil: the list has the keys)
	problem         string     // what is wrong with that text, once Enter tried it
	list            List
	paint           Paint
	width, height   int
	done, cancelled bool
}

func newSelect(title string, items []Item, a *Another, p Paint) *selectModel {
	m := &selectModel{title: render.Line(title), items: slices.Clone(items), another: a, paint: p, width: maxWidth, height: 24}
	m.filter = TextInput{Prompt: "  filter  ", Placeholder: "type to narrow the list", Paint: p}
	m.list = List{Columns: []Column{{}, {Flex: true}}, Paint: p, Empty: "nothing matches: backspace widens the list"}
	m.refilter()
	return m
}

// filtering: the filter's line shows (a list that scrolls, or one filtered already).
func (m *selectModel) filtering() bool { return len(m.items) > selectRows || m.filter.Value() != "" }

// refilter keeps the items whose name (or another of its names) holds the filter's text (any case), the selection on
// the first row.
func (m *selectModel) refilter() {
	m.showRows()
	m.list.Select(0)
	m.fit()
}

// matches: the item's name, or another of its names, holds text (lower case already).
func matches(it Item, text string) bool {
	return text == "" || slices.ContainsFunc(append([]string{it.Name}, it.Also...), func(name string) bool {
		return strings.Contains(strings.ToLower(name), text)
	})
}

// showRows lays out the rows the filter keeps, each with its note as it is now; the selection stays on its row.
func (m *selectModel) showRows() {
	text := strings.ToLower(strings.TrimSpace(m.filter.Value()))
	m.shown = nil
	var rows [][]string
	for i, it := range m.items {
		if matches(it, text) {
			m.shown = append(m.shown, i)
			rows = append(rows, []string{render.Line(it.Name), m.paint.Muted(render.Line(it.Note))})
		}
	}
	if m.another != nil {
		rows = append(rows, []string{anotherName, m.paint.Muted(render.Line(m.another.Note))})
	}
	m.list.SetRows(rows)
}

// fit shows as many rows as the terminal's height leaves (at most selectRows), saying how many the filter keeps, or
// how many there are when some are out of sight.
func (m *selectModel) fit() {
	chrome := 4 // the title, the footer, the blank line and the keys
	if m.filtering() {
		chrome++
	}
	m.list.Height = max(min(selectRows, m.height-chrome), 1)
	m.list.Footer = ""
	switch n := len(m.items); {
	case m.filter.Value() != "":
		m.list.Footer = fmt.Sprintf("%d of %d", len(m.shown), n)
	case len(m.list.Rows()) > m.list.Height:
		m.list.Footer = fmt.Sprintf("%d in all", n)
	}
	m.list.Select(m.list.Selected())
}

// Init reads the notes that come later, each on its own.
func (m *selectModel) Init() tea.Cmd {
	var reads []tea.Cmd
	for i, it := range m.items {
		if later := it.Later; later != nil {
			ctx := m.notes
			if ctx == nil {
				ctx = context.Background()
			}
			reads = append(reads, func() tea.Msg { return noteRead{i: i, note: later(ctx)} })
		}
	}
	return tea.Batch(reads...)
}

func (m *selectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 && msg.Height > 0 { // a terminal that says no size keeps the last
			m.width, m.height = min(msg.Width, maxWidth), msg.Height
			m.fit()
		}
	case noteRead:
		m.items[msg.i].Note = msg.note
		m.showRows()
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case tea.PasteMsg: // a terminal's bracketed paste: the text with the keys takes it
		m.edit(msg)
	}
	return m, nil
}

func (m *selectModel) key(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc", "ctrl+c":
		m.cancelled = true
		return tea.Quit
	case "enter":
		return m.enter()
	case "up", "down", "ctrl+p", "ctrl+n", "pgup", "pgdown", "home", "end":
		if m.typing == nil {
			m.list.Update(k)
			return nil
		}
	}
	m.edit(k)
	return nil
}

// edit hands a key or a paste to the text with the keys: the Another row's once chosen, else the filter's.
func (m *selectModel) edit(msg tea.Msg) {
	if m.typing != nil {
		if m.typing.Update(msg) && m.problem != "" {
			m.problem = m.check() // said already: it follows the typing
		}
		return
	}
	before := m.filter.Value()
	if m.filter.Update(msg) && m.filter.Value() != before {
		m.refilter()
	}
}

// enter chooses the selected row; the Another row becomes its text input, whose text the next Enter takes once checked.
func (m *selectModel) enter() tea.Cmd {
	switch at := m.list.Selected(); {
	case m.typing != nil:
		if m.problem = m.check(); m.problem != "" {
			return nil
		}
	case at < 0: // nothing matches
		return nil
	case at == len(m.shown): // the Another row
		m.typing = &TextInput{Prompt: render.Line(cmp.Or(m.another.Label, "name")) + "  ",
			Placeholder: render.Line(m.another.Placeholder), Paint: m.paint}
		m.typing.SetValue(strings.TrimSpace(m.filter.Value()))
		return nil
	}
	m.done = true
	return tea.Quit
}

// check: what is wrong with the Another row's text ("" when nothing is).
func (m *selectModel) check() string {
	switch {
	case m.typed() == "":
		return "type it, or esc to cancel"
	case m.another.Check != nil:
		if err := m.another.Check(m.typed()); err != nil {
			return render.Line(err.Error())
		}
	}
	return ""
}

func (m *selectModel) typed() string { return strings.TrimSpace(m.typing.Value()) }

// chosen: the selected row's item.
func (m *selectModel) chosen() int { return m.shown[m.list.Selected()] }

// View: the screen; a record ends with a line end (ended).
func (m *selectModel) View() tea.View { return tea.NewView(ended(m.screen(), m.done)) }

// ended: a choice's record with a line end after it. The program's exit erases the frame from the start of its last
// line down: that empty line goes, and the record stays above the command's next line.
func ended(screen string, done bool) string {
	if done && screen != "" {
		return screen + "\n"
	}
	return screen
}

// screen: the title, the filter's line, the list and the keys while asking (the Another row's text input once it is
// chosen); the title and the choice once chosen; nothing once cancelled.
func (m *selectModel) screen() string {
	w := m.width
	switch {
	case m.cancelled:
		return ""
	case m.done && m.typing != nil:
		return Cut(m.paint.Bold(m.title)+"  "+m.paint.Accent(render.Line(m.typed())), w)
	case m.done:
		return Cut(m.paint.Bold(m.title)+"  "+m.paint.Accent(render.Line(m.items[m.chosen()].Name)), w)
	}
	lines := []string{Cut(m.paint.Bold(m.title), w)}
	if m.typing != nil {
		lines = append(lines, m.paint.Accent("▸")+" "+m.typing.View(w-2))
		if m.problem != "" {
			at := 2 + ansi.StringWidth(m.typing.Prompt)
			lines = append(lines, Cut(strings.Repeat(" ", at)+m.paint.Mark(Fail)+" "+m.problem, w))
		}
		return strings.Join(append(lines, "", Hints(w, m.paint, Hint{"enter", "choose"}, Hint{"esc", "cancel"})), "\n")
	}
	hints := []Hint{{"↑↓", "move"}}
	if m.filtering() {
		lines = append(lines, m.filter.View(w))
		hints = append(hints, Hint{"type", "filter"})
	}
	lines = append(lines, m.list.View(w), "")
	hints = append(hints, Hint{"enter", "choose"}, Hint{"esc", "cancel"})
	return strings.Join(append(lines, Hints(w, m.paint, hints...)), "\n")
}
