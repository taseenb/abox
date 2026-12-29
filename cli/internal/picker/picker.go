// Package picker is the terminal model view (`abox model`, install's wizard): the roles table first (each role's
// model, variant, price and key), Enter on a role opens a search of the harness's catalog (the harness searches: Ask
// passes the typed text on), a model with variants asks for one, the changes are staged and saved together from a
// summary. It knows no harness: models, variants and keys come from the catalog's answer. Built on the ui kit.
package picker

import (
	"context"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ui"
)

// Ask is one catalog question (a page of Page models); the harness answers it.
type Ask func(ctx context.Context, q box.CatalogQuery) (*box.ModelCatalog, error)

// Role is a row of the roles table: Name as model set names it, Current its reference ("" none: a role then runs on
// the default model, and the default itself has none); Clear: it can be cleared (small: none; a role: the default);
// Price and Key: its model's, as model show says them ("4/20", and sealed, sign-in or no key).
type Role struct {
	Name, Current string
	Clear         bool
	Price, Key    string
}

// Choice is a role's new value: Ref (with its #variant), or Clear.
type Choice struct {
	Role, Ref string
	Clear     bool
}

// Options: defaults are Page 50 and Rows 10 (fewer on a short terminal); Debounce 0 asks at once.
type Options struct {
	Roles []Role
	Ask   Ask
	// Box and Harness name the header's view, "abox models · BOX · HARNESS" (each left out when "").
	Box, Harness string
	// Getenv: the terminal's environment, for its colours (NO_COLOR: none); nil: plain.
	Getenv   func(string) string
	Debounce time.Duration
	Page     int
	Rows     int
}

// ErrCancelled: left with Ctrl-C (after discarding the staged changes, if any), as a choice of the selection runner is
// (ui.ErrCancelled).
var ErrCancelled = ui.ErrCancelled

// pane: what the screen's lower part shows, and has the keys.
type pane int

const (
	paneRoles pane = iota
	paneSearch
	paneVariant
	paneSummary
	paneConfirm
)

// Model is the view's state (a bubbletea model).
type Model struct {
	ctx           context.Context
	o             Options
	paint         ui.Paint
	width, height int

	pane pane
	back pane // the pane the quit question returns to
	help bool
	note string // a word under the roles table, until the next key

	roles  ui.List
	staged map[string]Choice
	shown  map[string]Role // a staged role's row: its new model's price and key

	search
	radio   ui.Radio
	chosen  *box.CatalogModel // the model whose variant is asked
	confirm ui.Confirm
	ctrlC   bool // the quit question came from Ctrl-C

	done, left, cancelled bool
}

// New is the view over o, on the roles table.
func New(ctx context.Context, o Options) *Model {
	if o.Page <= 0 {
		o.Page = 50
	}
	if o.Rows <= 0 {
		o.Rows = 10
	}
	m := &Model{ctx: ctx, o: o, paint: ui.Paint{Plain: true}, width: 100, staged: map[string]Choice{}, shown: map[string]Role{}}
	if o.Getenv != nil {
		m.paint = ui.PaintFor(o.Getenv, true)
	}
	m.roles = ui.List{Columns: []ui.Column{{Title: "ROLE"}, {Title: "MODEL", Flex: true}, {Title: "VARIANT"},
		{Title: "$ IN/OUT", Right: true, Priority: 1}, {Title: "KEY"}}, MarkBefore: 1, Paint: m.paint,
		Marked: func(i int) bool { _, ok := m.staged[m.o.Roles[i].Name]; return ok }}
	m.results = ui.List{Columns: []ui.Column{{Title: "MODEL", Flex: true}, {Title: "$ IN/OUT", Right: true, Priority: 1},
		{Title: "CONTEXT", Priority: 2}, {Title: "KEY"}, {Title: "VARIANTS", Priority: 3}}, Height: m.resultRows(), Paint: m.paint}
	m.setRoles()
	return m
}

// Term is the terminal the view runs on (the selection runner's).
type Term = ui.Term

// Run shows the view on t through the selection runner (ui.Run) and returns the saved changes in the roles' order:
// none when left with q (or saved with nothing staged), ErrCancelled on Ctrl-C, ui.ErrNoTerminal when t is not a
// terminal (nothing drawn). Options.Getenv defaults to t's.
func Run(ctx context.Context, t Term, o Options) ([]Choice, error) {
	if len(o.Roles) == 0 {
		return nil, nil
	}
	if o.Getenv == nil {
		o.Getenv = t.Getenv
	}
	m := New(ctx, o)
	m.spin = ui.Frame
	final, err := ui.Run(ctx, t, m)
	if err != nil {
		return nil, err
	}
	m, ok := final.(*Model)
	switch {
	case !ok || m.cancelled:
		return nil, ErrCancelled
	case !m.done:
		return nil, nil
	}
	return m.Choices(), nil
}

// Choices: the staged changes, in the roles' order.
func (m *Model) Choices() []Choice {
	var out []Choice
	for _, r := range m.o.Roles {
		if c, ok := m.staged[r.Name]; ok {
			out = append(out, c)
		}
	}
	return out
}

func (m *Model) Init() tea.Cmd { return nil }

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.results.Height = m.resultRows()
	case tickMsg, answerMsg, spinMsg:
		return m, m.catalog(msg)
	case tea.KeyPressMsg:
		if m.waits(msg) {
			return m, nil
		}
		return m, m.key(msg)
	case tea.PasteMsg: // a terminal's bracketed paste: the search field takes it
		if m.waits(msg) {
			return m, nil
		}
		if m.pane == paneSearch && !m.help {
			before := m.input.Value()
			if m.input.Update(msg) && m.input.Value() != before {
				return m, m.typed()
			}
		}
	}
	return m, nil
}

func (m *Model) key(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	m.note = ""
	switch {
	case key == "ctrl+c" && m.pane == paneConfirm:
		return m.leave(true)
	case key == "ctrl+c":
		return m.quit(true)
	case m.help:
		m.help = false
		return nil
	}
	switch m.pane {
	case paneSearch:
		return m.searchKey(k)
	case paneVariant:
		return m.variantKey(k)
	case paneSummary:
		return m.summaryKey(key)
	case paneConfirm:
		m.confirm.Update(k)
		if yes, answered := m.confirm.Answer(); answered && yes {
			return m.leave(m.ctrlC)
		} else if answered {
			m.pane = m.back
		}
		return nil
	}
	switch key {
	case "enter":
		return m.open(m.roles.Selected())
	case "c":
		m.clear(m.roles.Selected())
	case "s":
		m.pane = paneSummary
	case "q", "esc":
		return m.quit(false)
	case "?":
		m.help = true
	default:
		m.roles.Update(k)
	}
	return nil
}

func (m *Model) variantKey(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		m.pane, m.chosen = paneSearch, nil
	case "enter":
		ref := m.chosen.Ref
		if i := m.radio.Selected(); i > 0 {
			ref += "#" + m.chosen.Variants[i-1]
		}
		m.stageModel(m.chosen, ref)
	default:
		m.radio.Update(k)
	}
	return nil
}

func (m *Model) summaryKey(key string) tea.Cmd {
	switch key {
	case "enter", "y":
		if len(m.staged) == 0 {
			return m.leave(false)
		}
		m.done = true
		return tea.Quit
	case "esc", "n":
		m.pane = paneRoles
	case "q":
		return m.quit(false)
	}
	return nil
}

// quit leaves, asking first when changes are staged.
func (m *Model) quit(ctrlC bool) tea.Cmd {
	n := len(m.staged)
	if n == 0 {
		return m.leave(ctrlC)
	}
	m.back, m.pane, m.ctrlC = m.pane, paneConfirm, ctrlC
	m.confirm = ui.Confirm{Question: fmt.Sprintf("Discard %s?", changes(n)), Yes: "Discard", No: "Keep editing", Paint: m.paint}
	return nil
}

func (m *Model) leave(ctrlC bool) tea.Cmd {
	m.cancelled, m.left = ctrlC, !ctrlC
	m.drop()
	return tea.Quit
}

func changes(n int) string {
	if n == 1 {
		return "1 change"
	}
	return fmt.Sprintf("%d changes", n)
}

// clear stages role i's clearing: small none, a role the default; the default cannot be cleared.
func (m *Model) clear(i int) {
	r := m.o.Roles[i]
	if !r.Clear {
		m.note = r.Name + " cannot be cleared: enter chooses its model"
		return
	}
	m.stage(i, Choice{Role: r.Name, Clear: true}, Role{Name: r.Name, Clear: true})
}

// stage records role i's change, shown as row; the role's model now (or none now, for a clearing) is no change.
func (m *Model) stage(i int, c Choice, row Role) {
	r := m.o.Roles[i]
	if (c.Clear && r.Current == "") || (!c.Clear && c.Ref == r.Current) {
		delete(m.staged, r.Name)
		delete(m.shown, r.Name)
	} else {
		m.staged[r.Name], m.shown[r.Name] = c, row
	}
	m.setRoles()
}

// now: role i's row as it will be once saved.
func (m *Model) now(i int) Role {
	if r, ok := m.shown[m.o.Roles[i].Name]; ok {
		return r
	}
	return m.o.Roles[i]
}
