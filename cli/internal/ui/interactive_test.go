package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// press turns words into key presses: "up", "ctrl+w", "alt+backspace", a single character, or text in quotes.
func press(words ...string) []tea.Msg {
	codes := map[string]rune{"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight, "home": tea.KeyHome,
		"end": tea.KeyEnd, "pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown, "enter": tea.KeyEnter, "esc": tea.KeyEscape,
		"tab": tea.KeyTab, "backspace": tea.KeyBackspace, "delete": tea.KeyDelete, "space": ' '}
	var out []tea.Msg
	for _, w := range words {
		mod := tea.KeyMod(0)
		if m, rest, ok := strings.Cut(w, "+"); ok && (m == "ctrl" || m == "alt") {
			mod, w = map[string]tea.KeyMod{"ctrl": tea.ModCtrl, "alt": tea.ModAlt}[m], rest
		}
		if c, ok := codes[w]; ok {
			k := tea.KeyPressMsg{Code: c, Mod: mod}
			if w == "space" {
				k.Text = " "
			}
			out = append(out, k)
			continue
		}
		if mod != 0 {
			out = append(out, tea.KeyPressMsg{Code: []rune(w)[0], Mod: mod})
			continue
		}
		for _, r := range strings.Trim(w, `"`) {
			out = append(out, tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	}
	return out
}

type updater interface{ Update(tea.Msg) bool }

func feed(u updater, words ...string) {
	for _, m := range press(words...) {
		u.Update(m)
	}
}

func TestTextInputEdits(t *testing.T) {
	in := &TextInput{Prompt: "Search: ", Placeholder: "type a model", Paint: plain}
	if got := in.View(60); got != "Search: ▌type a model" {
		t.Errorf("empty: %q", got)
	}
	for _, c := range []struct {
		keys []string
		want string // the value, | at the cursor
	}{
		{[]string{`"claude opus"`}, "claude opus|"},
		{[]string{"ctrl+w"}, "claude |"},
		{[]string{"alt+backspace"}, "|"},
		{[]string{`"anthropic/opus 5"`, "home", "alt+right"}, "anthropic/opus| 5"},
		{[]string{"alt+d"}, "anthropic/opus|"},
		{[]string{"left", "left", "backspace", "delete"}, "anthropic/o|s"},
		{[]string{"ctrl+a", "ctrl+k"}, "|"},
		{[]string{`"ab"`, "left", "ctrl+u"}, "|b"},
		{[]string{"ctrl+e", "\"\x1b[31m\""}, "b[31m|"},
	} {
		feed(in, c.keys...)
		v := []rune(in.Value())
		if got := string(v[:in.pos]) + "|" + string(v[in.pos:]); got != c.want {
			t.Errorf("%v: %q, want %q", c.keys, got, c.want)
		}
	}
	if in.Update(tea.KeyPressMsg{Code: tea.KeyUp}) || in.Update(tea.WindowSizeMsg{}) {
		t.Error("a key the input does not use is taken")
	}
	each(t, func(t *testing.T, width int, p Paint) {
		long := &TextInput{Prompt: "Search for lead: ", Paint: p}
		long.SetValue(strings.Repeat("abcdefghij", 12))
		for _, msg := range press("left", "left", "left") {
			long.Update(msg)
		}
		v := long.View(width)
		fits(t, "input", []string{v}, width)
		if s := ansi.Strip(v); !strings.HasSuffix(s, "efg▌hij") || !strings.HasPrefix(s, "Search for lead: …") {
			t.Errorf("scrolled at %d: %q", width, s)
		}
	})
}

func listOf(n int) *List {
	l := &List{Columns: []Column{{Title: "MODEL", Flex: true}, {Title: "$ IN/OUT", Right: true}, {Title: "VARIANTS", Priority: 1}},
		Height: 3, Empty: "no model matches", Footer: "more models match: type to narrow", Paint: plain}
	var rows [][]string
	for i := range n {
		rows = append(rows, []string{"provider/model-" + string(rune('a'+i)), "4/20", "none, low, high, max"})
	}
	l.SetRows(rows)
	return l
}

func TestListScrollsAndSays(t *testing.T) {
	l := listOf(5)
	feed(l, "down", "down", "down")
	if l.Selected() != 3 {
		t.Fatalf("selected %d", l.Selected())
	}
	lines := strings.Split(l.View(100), "\n")
	if len(lines) != 5 || !strings.HasPrefix(lines[0], "  MODEL") || !strings.HasPrefix(lines[3], "▸ provider/model-d") ||
		!strings.Contains(lines[1], "model-b") || lines[4] != "  more models match: type to narrow" {
		t.Errorf("scrolled:\n%s", strings.Join(lines, "\n"))
	}
	feed(l, "end")
	if l.Selected() != 4 || l.Update(press("down")[0]) {
		t.Errorf("end: %d", l.Selected())
	}
	feed(l, "pgup", "home")
	if l.Selected() != 0 {
		t.Errorf("home: %d", l.Selected())
	}
	l.SetRows(l.Rows()[:2])
	feed(l, "end")
	l.SetRows(l.Rows()[:1])
	if l.Selected() != 0 {
		t.Errorf("fewer rows: %d", l.Selected())
	}
	l.SetRows(nil)
	if l.Selected() != -1 || l.View(60) != "  MODEL  $ IN/OUT  VARIANTS\n  no model matches" {
		t.Errorf("empty: %d %q", l.Selected(), l.View(60))
	}
	if l.Empty = ""; l.View(60) != "  MODEL  $ IN/OUT  VARIANTS" {
		t.Errorf("nothing to say: %q", l.View(60))
	}
	each(t, func(t *testing.T, width int, p Paint) {
		l := listOf(4)
		l.Paint = p
		l.Rows()[1][0] = "provider/" + strings.Repeat("long-", 10)
		v := l.View(width)
		fits(t, "list", strings.Split(v, "\n"), width)
		escapes(t, "list", v, p)
		if head := ansi.Strip(strings.Split(v, "\n")[0]); strings.Contains(head, "VARIANTS") != (width == 100) {
			t.Errorf("columns at %d: %q", width, head)
		}
	})
}

// A list's marks stand in their own column, one space either side; an unfocused list keeps its ▸, neither bold nor
// accented.
func TestListMarksARowAndLosesFocus(t *testing.T) {
	l := &List{Columns: []Column{{Title: "ROLE"}, {Title: "MODEL", Flex: true}, {Title: "KEY"}}, MarkBefore: 1, Paint: plain}
	l.SetRows([][]string{{"default", "a/b", "sealed"}, {"reviewer", "c/d", "no key"}})
	if got := l.View(100); got != "  ROLE       MODEL  KEY\n▸ default    a/b    sealed\n  reviewer   c/d    no key" {
		t.Errorf("no mark yet:\n%s", got)
	}
	l.Marked = func(i int) bool { return i == 1 }
	l.Select(1)
	if got := l.View(100); got != "  ROLE       MODEL  KEY\n  default    a/b    sealed\n▸ reviewer ● c/d    no key" {
		t.Errorf("marked:\n%s", got)
	}
	if l.Columns[1].gap != 0 || len(l.Columns) != 3 || len(l.Rows()[1]) != 3 {
		t.Errorf("the view changed the list: %+v %v", l.Columns, l.Rows())
	}
	l.Paint = colour
	focused := strings.Split(l.View(100), "\n")[2]
	l.Unfocused = true
	blurred := strings.Split(l.View(100), "\n")[2]
	if ansi.Strip(blurred) != ansi.Strip(focused) || !strings.Contains(focused, "\x1b[1m") || strings.Contains(blurred, "\x1b[1m") {
		t.Errorf("unfocused:\n%q\n%q", focused, blurred)
	}
	each(t, func(t *testing.T, width int, p Paint) {
		l := listOf(4)
		l.Paint, l.MarkBefore, l.Marked = p, 1, func(i int) bool { return i%2 == 0 }
		v := l.View(width)
		fits(t, "marked list", strings.Split(v, "\n"), width)
		escapes(t, "marked list", v, p)
	})
}

func TestRadioAndChecklist(t *testing.T) {
	r := &Radio{Title: "Variant of anthropic/claude-opus-5-5", Options: []string{"no variant", "low", "high", "max"}, Paint: plain}
	r.Select(2)
	feed(r, "down", "down", "up")
	if r.Selected() != 2 || r.View(100) != "Variant of anthropic/claude-opus-5-5\n  ○ no variant\n  ○ low\n▸ ● high\n  ○ max" {
		t.Errorf("radio %d:\n%s", r.Selected(), r.View(100))
	}
	if r.Update(press("x")[0]) {
		t.Error("the radio took x")
	}
	c := &Checklist{Title: "Roles", Options: []string{"triage", "lead", "builder"}, Paint: plain}
	feed(c, "space", "down", "down", "space", "up", "x", "x")
	if got := c.Checked(); len(got) != 2 || got[0] != 0 || got[1] != 2 {
		t.Errorf("checked %v", got)
	}
	if c.View(100) != "Roles\n  [x] triage\n▸ [ ] lead\n  [x] builder" {
		t.Errorf("checklist:\n%s", c.View(100))
	}
	each(t, func(t *testing.T, width int, p Paint) {
		r := &Radio{Options: []string{strings.Repeat("v", 80)}, Paint: p}
		c := &Checklist{Options: []string{strings.Repeat("c", 80)}, Paint: p}
		fits(t, "radio", strings.Split(r.View(width), "\n"), width)
		fits(t, "checklist", strings.Split(c.View(width), "\n"), width)
		escapes(t, "radio", r.View(width), p)
	})
}

func TestConfirm(t *testing.T) {
	for keys, want := range map[string]bool{"enter": false, "tab enter": true, "y": true, "n": false, "esc": false, "right left enter": false} {
		c := &Confirm{Question: "Quit without saving 2 changes?", Yes: "Quit", No: "Keep editing", Paint: plain}
		feed(c, strings.Fields(keys)...)
		if yes, done := c.Answer(); !done || yes != want {
			t.Errorf("%s: %v %v", keys, yes, done)
		}
		if c.Update(press("y")[0]) {
			t.Errorf("%s: answered twice", keys)
		}
	}
	c := &Confirm{Question: "Quit without saving 2 changes?", Yes: "Quit", No: "Keep editing", Paint: plain}
	if got := c.View(100); got != "Quit without saving 2 changes?    Quit   [ Keep editing ]" {
		t.Errorf("one line: %q", got)
	}
	each(t, func(t *testing.T, width int, p Paint) {
		c := &Confirm{Question: strings.Repeat("Really? ", 9), Paint: p}
		fits(t, "confirm", strings.Split(c.View(width), "\n"), width)
	})
}

func TestHelpOverlay(t *testing.T) {
	h := &Help{Title: "Keys", Keys: []Hint{{"↑↓", "move"}, {"enter", "choose the role's model"}, {"s", "save"}}, Paint: plain}
	box := h.View(100)
	want := "╭─Keys───────────────────────────╮\n" +
		"│ ↑↓     move                    │\n" +
		"│ enter  choose the role's model │\n" +
		"│ s      save                    │\n" +
		"╰────────────────────────────────╯"
	if box != want {
		t.Errorf("help:\n%s\nwant\n%s", box, want)
	}
	base := strings.TrimSuffix(strings.Repeat(strings.Repeat("x", 60)+"\n", 7), "\n")
	over := strings.Split(Overlay(base, box, 60), "\n")
	if len(over) != 7 || over[0] != strings.Repeat("x", 60) || !strings.HasPrefix(over[1], strings.Repeat("x", 13)+"╭─Keys") ||
		!strings.HasSuffix(over[1], "╮"+strings.Repeat("x", 13)) {
		t.Errorf("overlay:\n%s", strings.Join(over, "\n"))
	}
	each(t, func(t *testing.T, width int, p Paint) {
		h := &Help{Title: "Keys", Keys: []Hint{{"enter", strings.Repeat("w", 120)}}, Paint: p}
		fits(t, "help", strings.Split(h.View(width), "\n"), width)
		fits(t, "overlay", strings.Split(Overlay(strings.Repeat("y", width), h.View(width), width), "\n"), width)
	})
	if SpinnerFrame(-1) != "⠏" || SpinnerFrame(10) != "⠋" {
		t.Error("the spinner's frames wrap")
	}
}
