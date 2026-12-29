package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

var (
	plain  = Paint{Plain: true}
	colour = Paint{Level: Level256, Theme: Theme("dark")}
)

// each runs f at the kit's two test widths, with and without colour.
func each(t *testing.T, f func(t *testing.T, width int, p Paint)) {
	for _, width := range []int{60, 100} {
		for _, p := range []Paint{plain, colour} {
			f(t, width, p)
		}
	}
}

func fits(t *testing.T, what string, lines []string, width int) {
	t.Helper()
	for _, l := range lines {
		if w := ansi.StringWidth(l); w > width {
			t.Errorf("%s: a line of %d cells at width %d: %q", what, w, width, l)
		}
	}
}

func escapes(t *testing.T, what string, text string, p Paint) {
	t.Helper()
	if has := strings.Contains(text, "\x1b"); has != !p.Plain {
		t.Errorf("%s: escapes %v with paint %+v: %q", what, has, p.Plain, text)
	}
}

// A locale of another encoding asks for ASCII, the first one set deciding; none at all is taken as UTF-8.
func TestASCIIOnly(t *testing.T) {
	for _, c := range []struct {
		vars map[string]string
		want bool
	}{
		{nil, false},
		{map[string]string{"LANG": "en_GB.UTF-8"}, false},
		{map[string]string{"LANG": "C.utf8"}, false},
		{map[string]string{"LANG": "C"}, true},
		{map[string]string{"LANG": "en_GB.UTF-8", "LC_ALL": "POSIX"}, true},
		{map[string]string{"LANG": "en_GB.ISO-8859-1", "LC_CTYPE": "UTF-8"}, false},
	} {
		getenv := func(k string) string { return c.vars[k] }
		if got := ASCIIOnly(getenv); got != c.want || PaintFor(getenv, false).ASCII != c.want || PaintFor(getenv, true).ASCII != c.want {
			t.Errorf("%v: %v, want %v", c.vars, got, c.want)
		}
	}
}

// abox's colour rule turns it off; a terminal gets 256 colours, 24-bit with COLORTERM.
func TestTheColourProfile(t *testing.T) {
	env := func(vars map[string]string) func(string) string { return func(k string) string { return vars[k] } }
	for _, c := range []struct {
		vars map[string]string
		want colorprofile.Profile
	}{
		{map[string]string{"TERM": "xterm-256color"}, colorprofile.ANSI256},
		{map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}, colorprofile.TrueColor},
		{map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}, colorprofile.ASCII},
		{map[string]string{"TERM": "dumb"}, colorprofile.ASCII},
		{map[string]string{"TERM": "xterm-256color", "ABOX_COLOR": "0"}, colorprofile.ASCII},
		{map[string]string{"TERM": "xterm"}, colorprofile.ANSI256},
	} {
		if got := ProfileOf(env(c.vars)); got != c.want {
			t.Errorf("%v: %v, want %v", c.vars, got, c.want)
		}
	}
}

// A command's lines: colour on a terminal only, never with NO_COLOR or on a dumb one; the theme from the environment.
func TestALinesPaint(t *testing.T) {
	env := func(vars map[string]string) func(string) string { return func(k string) string { return vars[k] } }
	for _, c := range []struct {
		vars     map[string]string
		terminal bool
		plain    bool
	}{
		{map[string]string{"TERM": "xterm-256color"}, true, false},
		{map[string]string{"TERM": "xterm-256color"}, false, true},
		{map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}, true, true},
		{map[string]string{"TERM": "dumb"}, true, true},
	} {
		p := PaintFor(env(c.vars), c.terminal)
		if p.Plain != c.plain || strings.Contains(p.Mark(OK)+p.Bold("x"), "\x1b") == c.plain {
			t.Errorf("%v terminal %v: %+v", c.vars, c.terminal, p)
		}
	}
	for vars, want := range map[string]string{"ABOX_THEME=light": "light", "COLORFGBG=0;15": "light", "COLORFGBG=15;0": "dark", "": "dark"} {
		k, v, _ := strings.Cut(vars, "=")
		if got := ThemeName(env(map[string]string{k: v})); got != want {
			t.Errorf("%s: %s, want %s", vars, got, want)
		}
	}
	if Theme("light").Name != "light" || Theme("nope").Name != "dark" {
		t.Error("the themes come from the tokens")
	}
}

func TestMarks(t *testing.T) {
	if plain.Mark(OK)+plain.Mark(Warn)+plain.Mark(Fail) != "✓!✗" {
		t.Errorf("marks: %q", plain.Mark(OK)+plain.Mark(Warn)+plain.Mark(Fail))
	}
	if ansi.Strip(colour.Mark(Fail)) != "✗" || colour.Mark(Fail) == "✗" {
		t.Errorf("a coloured mark: %q", colour.Mark(Fail))
	}
}

func TestKV(t *testing.T) {
	each(t, func(t *testing.T, width int, p Paint) {
		k := KV{Indent: "  "}
		k.Add("Box", "box-1")
		k.Add("Harness", "OpenCode 2.4.1, "+strings.Repeat("x", 120))
		lines := k.Lines(width, p)
		fits(t, "kv", lines, width)
		escapes(t, "kv", strings.Join(lines, ""), p)
		if got := ansi.Strip(lines[0]); got != "  Box      box-1" {
			t.Errorf("aligned: %q", got)
		}
		if !strings.HasSuffix(lines[1], "…") {
			t.Errorf("cut: %q", lines[1])
		}
	})
}

// A value of several lines continues under its first; MinLabel lines two blocks up.
func TestKVLinesAndAlignment(t *testing.T) {
	each(t, func(t *testing.T, width int, p Paint) {
		k := KV{MinLabel: 10}
		k.Add("Client", "abox 0.20.9")
		k.AddLines("Models", "default  a/b", "small    = default", strings.Repeat("m", 120))
		lines := k.Lines(width, p)
		fits(t, "kv lines", lines, width)
		want := []string{"Client      abox 0.20.9", "Models      default  a/b", "            small    = default"}
		for i, w := range want {
			if got := ansi.Strip(lines[i]); got != w {
				t.Errorf("line %d at %d: %q, want %q", i, width, got, w)
			}
		}
		if !strings.HasSuffix(lines[3], "…") || k.ValueWidth(width) != width-12 {
			t.Errorf("the long line at %d: %q (value width %d)", width, lines[3], k.ValueWidth(width))
		}
	})
	if (KV{}).ValueWidth(0) != 0 {
		t.Error("unbounded is 0")
	}
}

func table() Table {
	t := Table{Indent: "  ", Columns: []Column{{Title: "ROLE"}, {Title: "MODEL", Flex: true}, {Title: "$ IN/OUT", Right: true},
		{Title: "KEY"}, {Title: "VARIANTS", Priority: 2}, {Title: "CONTEXT", Priority: 1}}}
	t.Row("default", "deepseek/deepseek-flash", "0.15/0.6", "sealed", "none, low, high, max", "1M")
	t.Row("lead", "provider/a-model-with-a-long-reference", "4/20", "sign-in", "", "200K")
	return t
}

func TestTable(t *testing.T) {
	each(t, func(t *testing.T, width int, p Paint) {
		tb := table()
		lines := tb.Lines(width, p)
		fits(t, "table", lines, width)
		escapes(t, "table header", lines[0], p)
		head := ansi.Strip(lines[0])
		if !strings.HasPrefix(head, "  ROLE     MODEL") {
			t.Errorf("header at %d: %q", width, head)
		}
		// 60 columns: VARIANTS (the highest priority) goes first, then CONTEXT; the model is cut
		if narrow := width == 60; strings.Contains(head, "VARIANTS") == narrow || strings.Contains(head, "CONTEXT") == narrow {
			t.Errorf("columns at %d: %q", width, head)
		}
		if row := ansi.Strip(lines[2]); strings.Contains(row, "…") != (width == 60) {
			t.Errorf("the long model at %d: %q", width, row)
		}
		if !strings.Contains(ansi.Strip(lines[1]), "deepseek/deepseek-flash") {
			t.Errorf("a short model is cut at %d: %q", width, lines[1])
		}
	})
	// right alignment, no trailing space, unbounded width keeps everything
	tb := table()
	lines := tb.Lines(0, plain)
	if strings.Contains(lines[1], "…") || strings.HasSuffix(lines[1], " ") {
		t.Errorf("unbounded: %q", lines[1])
	}
	if i, j := strings.Index(lines[0], "$ IN/OUT")+len("$ IN/OUT"), strings.Index(lines[1], "0.15/0.6")+len("0.15/0.6"); i != j {
		t.Errorf("the price is not right-aligned:\n%s\n%s", lines[0], lines[1])
	}
	// a coloured cell is measured without its escapes
	c := Table{Columns: []Column{{Title: "A"}, {Title: "B"}}}
	c.Row(colour.Mark(OK)+" ok", "x")
	c.Row("plain", "y")
	got := c.Lines(0, plain)
	at := func(s, sub string) int { return ansi.StringWidth(s[:strings.Index(s, sub)]) }
	if at(ansi.Strip(got[1]), "x") != at(got[2], "y") {
		t.Errorf("escapes counted as width:\n%q\n%q", ansi.Strip(got[1]), got[2])
	}
	if titleless := (Table{Columns: []Column{{}, {}}, Rows: [][]string{{"a", "b"}}}).Lines(0, plain); len(titleless) != 1 || titleless[0] != "a  b" {
		t.Errorf("no titles, no header: %q", titleless)
	}
}

func TestSectionAndHints(t *testing.T) {
	each(t, func(t *testing.T, width int, p Paint) {
		s := Section("Models", []string{"default  " + strings.Repeat("m", 90)}, width, p)
		fits(t, "section", s, width)
		if ansi.Strip(s[0]) != "Models" || !strings.HasPrefix(s[1], "  default") {
			t.Errorf("section: %q", s)
		}
		h := Hints(width, p, Hint{"↑↓", "move"}, Hint{"enter", "choose"}, Hint{"esc", "back to the roles"},
			Hint{"s", "save"}, Hint{"q", "quit"}, Hint{"?", "help"}, Hint{"c", "clear the role"})
		fits(t, "hints", []string{h}, width)
		escapes(t, "hints", h, p)
		if !strings.HasPrefix(ansi.Strip(h), "↑↓ move · enter choose") {
			t.Errorf("hints: %q", h)
		}
		if narrow := width == 60; strings.Contains(ansi.Strip(h), "clear the role") == narrow {
			t.Errorf("the last hint at %d: %q", width, ansi.Strip(h))
		}
	})
}

// A rule is a line of ─ in the edge's colour; Spread puts two texts at a line's ends, the left one cut when they meet.
func TestRuleAndSpread(t *testing.T) {
	if Rule(5, plain) != "─────" || Rule(0, plain) != "" {
		t.Errorf("rule: %q %q", Rule(5, plain), Rule(0, plain))
	}
	for _, c := range []struct {
		left, right string
		width       int
		want        string
	}{
		{"abox models · box", "2 unsaved", 30, "abox models · box    2 unsaved"},
		{"abox models · a long box name", "2 unsaved", 30, "abox models · a lo…  2 unsaved"},
		{"abox models", "", 30, "abox models"},
		{"abox models", "2 unsaved", 0, "abox models  2 unsaved"},
		{"abox models", "a right text far too long", 20, "abox models"},
	} {
		if got := Spread(c.left, c.right, c.width); got != c.want {
			t.Errorf("%q %q at %d: %q, want %q", c.left, c.right, c.width, got, c.want)
		}
	}
	each(t, func(t *testing.T, width int, p Paint) {
		r, s := Rule(width, p), Spread(p.Bold(strings.Repeat("l", 120)), p.Accent("right"), width)
		fits(t, "rule", []string{r, s}, width)
		escapes(t, "rule", r, p)
		if ansi.StringWidth(r) != width || ansi.StringWidth(s) != width || !strings.HasSuffix(ansi.Strip(s), "…  right") {
			t.Errorf("at %d: %q %q", width, r, s)
		}
	})
}
