package picker

import (
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ui"
)

// search is the lower pane's search of the harness's catalog for one role: typing asks (after a pause), the newest
// question's answer alone is listed, Enter right after typing acts on that answer.
type search struct {
	editing  int // the role whose model is searched
	input    ui.TextInput
	results  ui.List
	seq      int  // the newest question's; an answer to an older one is dropped
	pending  bool // a question waits for a pause in the typing
	asking   bool // a question is out, or waits
	enterDue bool // Enter came while asking: it acts on the answer
	// held: the keys (and pastes) typed while Enter waits on its answer; they act after its choice, in their order, as
	// a person typing ahead means them (Esc and Ctrl-C act at once)
	held []tea.Msg
	err  string
	// failed: Enter came while asking and the answer was an error: nothing was chosen (a line under the results)
	failed   bool
	answer   *box.ModelCatalog
	spin     time.Duration // the spinner's frame (0: it stays still)
	spinning bool
	frame    int
}

type answerMsg struct {
	seq int
	cat *box.ModelCatalog
	err error
}

type tickMsg struct{ seq int }

type spinMsg struct{}

// open: role i's search, asked at once with no words (the catalog's first page, providers with a key first).
func (m *Model) open(i int) tea.Cmd {
	if i < 0 {
		return nil
	}
	m.editing, m.pane, m.roles.Unfocused = i, paneSearch, true
	m.input = ui.TextInput{Prompt: "Search for " + m.o.Roles[i].Name + ": ", Placeholder: "a name, alias or provider",
		Paint: m.paint}
	m.answer, m.err = nil, ""
	m.setResults()
	return m.ask()
}

// closeSearch: back to the roles table; an answer on its way is dropped.
func (m *Model) closeSearch() {
	m.drop()
	m.pane, m.chosen, m.roles.Unfocused = paneRoles, nil, false
}

func (m *Model) drop() {
	m.seq++
	m.pending, m.asking, m.enterDue, m.failed, m.held = false, false, false, false, nil
}

// ask asks the catalog now: a new question, an older answer dropped when it comes.
func (m *Model) ask() tea.Cmd {
	m.seq++
	m.pending, m.asking, m.err, m.failed = false, true, "", false
	seq, q := m.seq, box.CatalogQuery{Query: strings.TrimSpace(m.input.Value()), Limit: m.o.Page}
	ask, ctx := m.o.Ask, m.ctx
	return tea.Batch(func() tea.Msg {
		cat, err := ask(ctx, q)
		return answerMsg{seq: seq, cat: cat, err: err}
	}, m.spinner())
}

// typed: the words changed; the question waits for a pause in the typing.
func (m *Model) typed() tea.Cmd {
	m.enterDue, m.failed = false, false
	if m.o.Debounce <= 0 {
		return m.ask()
	}
	m.seq++
	m.pending, m.asking = true, true
	seq := m.seq
	return tea.Batch(tea.Tick(m.o.Debounce, func(time.Time) tea.Msg { return tickMsg{seq: seq} }), m.spinner())
}

// spinner: the spinner's next frame, while a question is out (one clock at a time).
func (m *Model) spinner() tea.Cmd {
	if m.spin <= 0 || m.spinning {
		return nil
	}
	m.spinning = true
	return tea.Tick(m.spin, func(time.Time) tea.Msg { return spinMsg{} })
}

// catalog takes the search's messages: the typing's pause, an answer, the spinner's frame.
func (m *Model) catalog(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tickMsg:
		if msg.seq == m.seq && m.pending {
			return m.ask()
		}
	case spinMsg:
		m.spinning = false
		if m.asking {
			m.frame++
			return m.spinner()
		}
	case answerMsg:
		if msg.seq != m.seq {
			return nil
		}
		m.asking, m.answer, m.err = false, msg.cat, ""
		if msg.err != nil {
			m.answer, m.err = nil, msg.err.Error()
		}
		m.setResults()
		if m.enterDue {
			held := m.held
			m.enterDue, m.held = false, nil
			if msg.err != nil { // the Enter typed before the answer chose nothing: said, not passed over (the keys typed
				// ahead were meant for after a choice: dropped)
				m.failed = true
				return nil
			}
			cmd := m.choose()
			if m.pane == paneSearch { // nothing matched: nothing was chosen, and the keys typed ahead are dropped
				return cmd
			}
			return m.replay(cmd, held)
		}
	}
	return nil
}

// replay: the keys typed while Enter waited, after its choice (cmd), each as if typed now: one may open a search and
// wait again, and then the rest wait with it.
func (m *Model) replay(cmd tea.Cmd, held []tea.Msg) tea.Cmd {
	cmds := []tea.Cmd{cmd}
	for _, msg := range held {
		_, next := m.Update(msg)
		cmds = append(cmds, next)
	}
	return tea.Batch(cmds...)
}

// waits: msg is typed while Enter waits on its answer, and is held for after its choice (Esc and Ctrl-C are not).
func (m *Model) waits(msg tea.Msg) bool {
	if m.pane != paneSearch || !m.enterDue {
		return false
	}
	if k, ok := msg.(tea.KeyPressMsg); ok && (k.String() == "esc" || k.String() == "ctrl+c") {
		return false
	}
	m.held = append(m.held, msg)
	return true
}

func (m *Model) searchKey(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		m.closeSearch()
	case "enter":
		switch {
		case m.pending, m.err != "" && !m.asking: // typed, then Enter at once (or after a failed search): the question
			// is asked now, and Enter acts on its answer
			m.enterDue = true
			return m.ask()
		case m.asking:
			m.enterDue = true
		default:
			return m.choose()
		}
	case "up", "down", "pgup", "pgdown", "ctrl+p", "ctrl+n":
		m.results.Update(k)
	default:
		before := m.input.Value()
		if m.input.Update(k) && m.input.Value() != before {
			return m.typed()
		}
	}
	return nil
}

// choose: the selected model; one with variants asks for its variant, the role's now preselected.
func (m *Model) choose() tea.Cmd {
	i := m.results.Selected()
	if m.pane != paneSearch || m.answer == nil || i < 0 {
		return nil
	}
	md := &m.answer.Models[i]
	if len(md.Variants) == 0 {
		m.stageModel(md, md.Ref)
		return nil
	}
	none := "no variant"
	if md.DefaultVariant != "" {
		none += " (the model's default: " + md.DefaultVariant + ")"
	}
	m.chosen, m.pane = md, paneVariant
	m.radio = ui.Radio{Title: "Variant of " + md.Ref + " for " + m.o.Roles[m.editing].Name, Options: append([]string{none}, md.Variants...),
		Paint: m.paint}
	if now := m.now(m.editing).Current; box.StripVariant(now) == md.Ref {
		if _, _, v, _ := box.ParseModelRef(now); v != "" {
			m.radio.Select(1 + slices.Index(md.Variants, v))
		}
	}
	return nil
}

// stageModel stages ref (md's, with its variant) for the role searched, and goes back to the roles table.
func (m *Model) stageModel(md *box.CatalogModel, ref string) {
	r := m.o.Roles[m.editing]
	p := m.provider(md.Provider)
	m.stage(m.editing, Choice{Role: r.Name, Ref: ref}, Role{Name: r.Name, Current: ref, Clear: r.Clear, Price: CostText(md.Cost),
		Key: KeyWord(p.KeySealed, p.SignIn)})
	m.closeSearch()
}

func (m *Model) provider(id string) box.CatalogProvider {
	if m.answer != nil {
		for _, p := range m.answer.Providers {
			if p.ID == id {
				return p
			}
		}
	}
	return box.CatalogProvider{ID: id}
}

// setResults lists the answer's models in its order (the harness puts the providers with a key first); with no words
// typed, the role's model now is under the cursor, else the first.
func (m *Model) setResults() {
	var rows [][]string
	sel := 0
	if m.answer != nil {
		now := box.StripVariant(m.now(m.editing).Current)
		for i, md := range m.answer.Models {
			p := m.provider(md.Provider)
			variants := ""
			if n := len(md.Variants); n > 0 {
				variants = strconv.Itoa(n)
			}
			rows = append(rows, []string{md.Ref, m.priceCell(CostText(md.Cost)), strings.TrimSuffix(ContextText(md.Context), " context"),
				m.keyCell(KeyWord(p.KeySealed, p.SignIn)), variants})
			if md.Ref == now && m.input.Value() == "" {
				sel = i
			}
		}
	}
	m.results.SetRows(rows)
	m.results.Select(sel)
	m.results.Empty, m.results.Footer = "", ""
	switch {
	case m.err != "":
		m.results.Empty = "! the catalog did not answer: " + m.err
	case m.answer != nil && len(m.answer.Models) == 0:
		m.results.Empty = "no model matches"
	case m.answer != nil && m.answer.Next != "":
		m.results.Footer = "more models match: type to narrow"
	}
}

// resultRows: the results shown at once, fewer on a short terminal (at least 3).
func (m *Model) resultRows() int {
	if m.height <= 0 {
		return m.o.Rows
	}
	return max(3, min(m.o.Rows, m.height-len(m.o.Roles)-8))
}
