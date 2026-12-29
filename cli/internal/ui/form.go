package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/taseenb/abox/cli/internal/render"
)

// Field is one question of a Form: its Label, and exactly one of Radio, Confirm, TextInput and Checklist, the
// answer's place: it holds the default when the form opens and gets the answer when the form ends (untouched when it
// is cancelled).
type Field struct {
	Label string
	// Radio: one of Options (an enum); a default that is not one of them chooses the first.
	Radio *string
	// Confirm: yes or no.
	Confirm *bool
	// TextInput: a line of text. Placeholder shows while it is empty; Secret shows it as • (and its record as
	// "hidden"); Check says what is wrong with it, under the field, and the form does not move on until it is right.
	TextInput   *string
	Placeholder string
	Secret      bool
	Check       func(string) error
	// Checklist: some of Options (a set), in their order.
	Checklist *[]string
	Options   []string
}

// Form asks fields on t, one at a time: Enter or Tab moves to the next field, Shift+Tab back, Enter on the last ends
// the form and writes each answer to its field; Esc or Ctrl-C cancels. In a field, ↑/↓ move in a Radio or a Checklist
// (Space ticks), ←/→ in a Confirm (y and n answer it and move on). ErrNoTerminal when t is not a terminal,
// ErrCancelled when left; a field that sets none (or more than one) of its answer's places is an error, before asking.
// The lines that stay are the title and each field's answer.
func Form(ctx context.Context, t Term, title string, fields []Field) error {
	m, err := newForm(title, fields, t.paint())
	if err != nil {
		return err
	}
	if !t.asks() {
		return ErrNoTerminal
	}
	if len(fields) == 0 {
		return nil
	}
	final, err := run(ctx, t, m)
	if err != nil {
		return err
	}
	m = final.(*formModel)
	if !m.done {
		return ErrCancelled
	}
	for _, p := range m.parts {
		p.answer()
	}
	return nil
}

// formLabel: the widest a label shows in a field's line.
const formLabel = 32

// formModel is Form's program: the fields, the one with the keys (at), and how it ended.
type formModel struct {
	title           string
	parts           []*formPart
	at              int
	labels          int // the labels' width
	paint           Paint
	width           int
	done, cancelled bool
}

// formPart is a field and its component (one of radio, confirm, text, list); problem: what Check said, once the form
// tried to move past the field.
type formPart struct {
	f       Field
	label   string
	radio   *Radio
	confirm *Confirm
	text    *TextInput
	list    *Checklist
	problem string
}

func newForm(title string, fields []Field, p Paint) (*formModel, error) {
	m := &formModel{title: render.Line(title), paint: p, width: maxWidth}
	for _, f := range fields {
		m.labels = max(m.labels, min(ansi.StringWidth(render.Line(f.Label)), formLabel))
	}
	for _, f := range fields {
		part, err := m.newPart(f)
		if err != nil {
			return nil, err
		}
		m.parts = append(m.parts, part)
	}
	return m, nil
}

func (m *formModel) newPart(f Field) (*formPart, error) {
	set := 0
	for _, on := range []bool{f.Radio != nil, f.Confirm != nil, f.TextInput != nil, f.Checklist != nil} {
		if on {
			set++
		}
	}
	if set != 1 {
		return nil, fmt.Errorf("form field %q: set one of Radio, Confirm, TextInput and Checklist", f.Label)
	}
	if (f.Radio != nil || f.Checklist != nil) && len(f.Options) == 0 {
		return nil, fmt.Errorf("form field %q: no options to choose from", f.Label)
	}
	part := &formPart{f: f, label: render.Line(f.Label)}
	shown := pad(Cut(part.label, m.labels), m.labels, false)
	options := make([]string, len(f.Options))
	for i, o := range f.Options {
		options[i] = render.Line(o)
	}
	switch {
	case f.Radio != nil:
		part.radio = &Radio{Title: part.label, Options: options, Paint: m.paint}
		part.radio.Select(max(slices.Index(f.Options, *f.Radio), 0))
	case f.Confirm != nil:
		part.confirm = &Confirm{Question: shown, Paint: m.paint}
		part.confirm.Focus(*f.Confirm)
	case f.TextInput != nil:
		part.text = &TextInput{Prompt: "  " + shown + "  ", Placeholder: render.Line(f.Placeholder), Mask: f.Secret, Paint: m.paint}
		part.text.SetValue(*f.TextInput)
	default:
		part.list = &Checklist{Title: part.label, Options: options, Paint: m.paint}
		for i, o := range f.Options {
			part.list.Set(i, slices.Contains(*f.Checklist, o))
		}
	}
	return part, nil
}

// answer writes the part's answer to its field.
func (p *formPart) answer() {
	switch {
	case p.radio != nil:
		*p.f.Radio = p.f.Options[p.radio.Selected()]
	case p.confirm != nil:
		*p.f.Confirm = p.confirm.YesFocused()
	case p.text != nil:
		*p.f.TextInput = p.text.Value()
	default:
		chosen := []string{}
		for _, i := range p.list.Checked() {
			chosen = append(chosen, p.f.Options[i])
		}
		*p.f.Checklist = chosen
	}
}

// check: what the field's Check says is wrong with its text ("" when nothing is).
func (p *formPart) check() string {
	if p.text == nil || p.f.Check == nil {
		return ""
	}
	if err := p.f.Check(p.text.Value()); err != nil {
		return render.Line(err.Error())
	}
	return ""
}

func (m *formModel) Init() tea.Cmd { return nil }

func (m *formModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 { // a terminal that says no size keeps the last
			m.width = min(msg.Width, maxWidth)
		}
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case tea.PasteMsg: // a terminal's bracketed paste: the text field with the keys takes it
		if p := m.parts[m.at]; p.text != nil && p.text.Update(msg) && p.problem != "" {
			p.problem = p.check()
		}
	}
	return m, nil
}

func (m *formModel) key(k tea.KeyPressMsg) tea.Cmd {
	p := m.parts[m.at]
	switch key := k.String(); {
	case key == "esc" || key == "ctrl+c":
		m.cancelled = true
		return tea.Quit
	case key == "shift+tab":
		m.at = max(m.at-1, 0)
	case key == "enter" || key == "tab":
		return m.next(key == "enter")
	case p.confirm != nil && (key == "y" || key == "n"):
		p.confirm.Focus(key == "y")
		return m.next(true)
	case p.radio != nil:
		p.radio.Update(k)
	case p.confirm != nil:
		p.confirm.Update(k)
	case p.list != nil:
		p.list.Update(k)
	default:
		if p.text.Update(k) && p.problem != "" {
			p.problem = p.check() // said already: it follows the typing
		}
	}
	return nil
}

// next moves past the field with the keys when its text is right; on the last, end ends the form. Only the field with
// the keys changes, and each was right when the keys moved past it, so the last one's check is the form's.
func (m *formModel) next(end bool) tea.Cmd {
	p := m.parts[m.at]
	if p.problem = p.check(); p.problem != "" {
		return nil
	}
	switch {
	case m.at < len(m.parts)-1:
		m.at++
	case end:
		m.done = true
		return tea.Quit
	}
	return nil
}

func (m *formModel) View() tea.View { return tea.NewView(ended(m.screen(), m.done)) }

// screen: the title, each field (the one with the keys open, the others as their answer) and the keys while asking;
// the title and the answers once done; nothing once cancelled.
func (m *formModel) screen() string {
	if m.cancelled {
		return ""
	}
	w := m.width
	lines := []string{Cut(m.paint.Bold(m.title), w)}
	for i, p := range m.parts {
		if i == m.at && !m.done {
			lines = append(lines, m.open(p)...)
		} else {
			lines = append(lines, Cut("  "+pad(Cut(p.label, m.labels), m.labels, false)+"  "+m.said(p), w))
		}
		if p.problem != "" && !m.done {
			lines = append(lines, Cut(strings.Repeat(" ", m.labels+4)+m.paint.Mark(Fail)+" "+p.problem, w))
		}
	}
	if !m.done {
		lines = append(lines, "", Hints(w, m.paint, m.hints()...))
	}
	return strings.Join(lines, "\n")
}

// open: the field with the keys, drawn by its component.
func (m *formModel) open(p *formPart) []string {
	w := m.width
	var view string
	switch {
	case p.text != nil:
		return []string{p.text.View(w)}
	case p.radio != nil:
		view = p.radio.View(w - 2)
	case p.confirm != nil:
		view = p.confirm.View(w - 2)
	default:
		view = p.list.View(w - 2)
	}
	lines := strings.Split(view, "\n")
	for i, l := range lines {
		lines[i] = "  " + l
	}
	return lines
}

// said: the field's answer, as its line shows it.
func (m *formModel) said(p *formPart) string {
	switch {
	case p.radio != nil:
		return p.radio.Options[p.radio.Selected()]
	case p.confirm != nil:
		if p.confirm.YesFocused() {
			return "yes"
		}
		return "no"
	case p.text != nil:
		switch {
		case p.text.Value() == "":
			return m.paint.Muted("none")
		case p.f.Secret:
			return m.paint.Muted("hidden")
		}
		return render.Line(p.text.Value())
	}
	var ticked []string
	for _, i := range p.list.Checked() {
		ticked = append(ticked, p.list.Options[i])
	}
	if len(ticked) == 0 {
		return m.paint.Muted("none")
	}
	return strings.Join(ticked, ", ")
}

// hints: the keys of the field with the keys, then the form's.
func (m *formModel) hints() []Hint {
	p := m.parts[m.at]
	var hints []Hint
	switch {
	case p.radio != nil:
		hints = append(hints, Hint{"↑↓", "choose"})
	case p.confirm != nil:
		hints = append(hints, Hint{"←→", "choose"})
	case p.list != nil:
		hints = append(hints, Hint{"↑↓", "move"}, Hint{"space", "tick"})
	}
	if m.at == len(m.parts)-1 {
		hints = append(hints, Hint{"enter", "done"})
	} else {
		hints = append(hints, Hint{"enter", "next"})
	}
	if m.at > 0 {
		hints = append(hints, Hint{"shift+tab", "back"})
	}
	return append(hints, Hint{"esc", "cancel"})
}
