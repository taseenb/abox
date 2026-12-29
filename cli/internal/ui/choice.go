package ui

import (
	"cmp"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Radio is a single choice: ↑/↓ move, the chosen option ● and the others ○, the cursor ▸.
type Radio struct {
	Title   string
	Options []string
	Paint   Paint
	sel     int
}

func (r *Radio) Selected() int { return r.sel }

func (r *Radio) Select(i int) { r.sel = max(min(i, len(r.Options)-1), 0) }

func (r *Radio) Update(msg tea.Msg) bool {
	k, ok := keyOf(msg)
	if !ok {
		return false
	}
	at := r.sel
	switch k.String() {
	case "up", "ctrl+p", "k":
		r.Select(r.sel - 1)
	case "down", "ctrl+n", "j":
		r.Select(r.sel + 1)
	case "home":
		r.Select(0)
	case "end":
		r.Select(len(r.Options) - 1)
	default:
		return false
	}
	return r.sel != at
}

func (r *Radio) View(width int) string {
	var lines []string
	if r.Title != "" {
		lines = append(lines, Cut(r.Paint.Bold(r.Title), width))
	}
	for i, o := range r.Options {
		cursor, dot, text := "  ", r.Paint.Muted("○"), o
		if i == r.sel {
			cursor, dot, text = r.Paint.Accent("▸ "), r.Paint.Accent("●"), r.Paint.Bold(o)
		}
		lines = append(lines, Cut(cursor+dot+" "+text, width))
	}
	return strings.Join(lines, "\n")
}

// Checklist is a multiple choice: ↑/↓ move the cursor (▸), Space ticks or clears the option under it ([x]).
type Checklist struct {
	Title   string
	Options []string
	Paint   Paint
	sel     int
	checked map[int]bool
}

func (c *Checklist) Checked() []int {
	var out []int
	for i := range c.Options {
		if c.checked[i] {
			out = append(out, i)
		}
	}
	return out
}

func (c *Checklist) Set(i int, on bool) {
	if c.checked == nil {
		c.checked = map[int]bool{}
	}
	if i >= 0 && i < len(c.Options) {
		c.checked[i] = on
	}
}

func (c *Checklist) Update(msg tea.Msg) bool {
	k, ok := keyOf(msg)
	if !ok || len(c.Options) == 0 {
		return false
	}
	switch k.String() {
	case "up", "ctrl+p", "k":
		if c.sel == 0 {
			return false
		}
		c.sel--
	case "down", "ctrl+n", "j":
		if c.sel == len(c.Options)-1 {
			return false
		}
		c.sel++
	case "space", "x":
		c.Set(c.sel, !c.checked[c.sel])
	default:
		return false
	}
	return true
}

func (c *Checklist) View(width int) string {
	var lines []string
	if c.Title != "" {
		lines = append(lines, Cut(c.Paint.Bold(c.Title), width))
	}
	for i, o := range c.Options {
		cursor, box := "  ", c.Paint.Muted("[ ]")
		if c.checked[i] {
			box = c.Paint.Status("ok", "[x]")
		}
		if i == c.sel {
			cursor, o = c.Paint.Accent("▸ "), c.Paint.Bold(o)
		}
		lines = append(lines, Cut(cursor+box+" "+o, width))
	}
	return strings.Join(lines, "\n")
}

// Confirm asks a yes/no question: ←/→ or Tab move between the answers, Enter takes the focused one, y and n answer,
// Esc is no. No is focused first.
type Confirm struct {
	Question string
	Yes, No  string // the answers' words ("" : Yes, No)
	Paint    Paint
	focusYes bool
	answered bool
	answer   bool
}

// Answer: the answer, and whether one was given.
func (c *Confirm) Answer() (yes, answered bool) { return c.answer, c.answered }

// YesFocused: the focused answer is yes (Enter would take it); Focus focuses yes or no.
func (c *Confirm) YesFocused() bool { return c.focusYes }

func (c *Confirm) Focus(yes bool) { c.focusYes = yes }

func (c *Confirm) Update(msg tea.Msg) bool {
	k, ok := keyOf(msg)
	if !ok || c.answered {
		return false
	}
	switch k.String() {
	case "left", "right", "tab", "shift+tab", "h", "l":
		c.focusYes = !c.focusYes
	case "enter":
		c.answered, c.answer = true, c.focusYes
	case "y":
		c.answered, c.answer = true, true
	case "n", "esc":
		c.answered, c.answer = true, false
	default:
		return false
	}
	return true
}

func (c *Confirm) View(width int) string {
	yes, no := cmp.Or(c.Yes, "Yes"), cmp.Or(c.No, "No")
	button := func(label string, focused bool) string {
		if focused {
			return c.Paint.Accent(c.Paint.Bold("[ " + label + " ]"))
		}
		return c.Paint.Muted("  " + label + "  ")
	}
	buttons := button(yes, c.focusYes) + " " + button(no, !c.focusYes)
	if width > 0 && ansi.StringWidth(c.Question)+2+ansi.StringWidth(ansi.Strip(buttons)) > width {
		return Cut(c.Paint.Bold(c.Question), width) + "\n" + Cut(buttons, width)
	}
	return c.Paint.Bold(c.Question) + "  " + buttons
}
