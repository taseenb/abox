package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Mark is a line's state: ✓ done, ! a warning, ✗ failed.
type Mark int

const (
	OK Mark = iota
	Warn
	Fail
)

func (m Mark) String() string {
	switch m {
	case Warn:
		return "!"
	case Fail:
		return "✗"
	}
	return "✓"
}

func (m Mark) status() string {
	switch m {
	case Warn:
		return "warn"
	case Fail:
		return "fail"
	}
	return "ok"
}

// Mark is m's glyph in its colour.
func (p Paint) Mark(m Mark) string { return p.Status(m.status(), m.String()) }

// Heading is a title: bold.
func (p Paint) Heading(s string) string { return p.Bold(s) }

// Cut keeps s within width cells, ending it with … when cut; width 0 or less keeps it whole.
func Cut(s string, width int) string {
	if width <= 0 || ansi.StringWidth(s) <= width {
		return s
	}
	return ansi.Truncate(s, width, "…")
}

func pad(s string, width int, right bool) string {
	gap := width - ansi.StringWidth(s)
	if gap <= 0 {
		return s
	}
	if right {
		return strings.Repeat(" ", gap) + s
	}
	return s + strings.Repeat(" ", gap)
}

// KV is a block of label and value lines, the values aligned after the widest label, or at MinLabel cells so blocks
// line up. A value of several lines (AddLines: a table's) continues under its first.
type KV struct {
	Indent   string
	MinLabel int
	rows     []kvRow
}

type kvRow struct {
	label  string
	values []string
}

func (k *KV) Add(label, value string) { k.AddLines(label, value) }

// AddLines adds a value of several lines: the first beside the label, the others under it.
func (k *KV) AddLines(label string, values ...string) {
	k.rows = append(k.rows, kvRow{label, values})
}

// ValueWidth is what a value has at width (0: unbounded): the width less the indent and the labels.
func (k KV) ValueWidth(width int) int {
	if width <= 0 {
		return 0
	}
	return max(width-ansi.StringWidth(k.Indent)-k.labelWidth()-2, 1)
}

func (k KV) labelWidth() int {
	w := k.MinLabel
	for _, r := range k.rows {
		w = max(w, ansi.StringWidth(r.label))
	}
	return w
}

// Lines: the block at width (0: unbounded), the labels muted; a value too long is cut with ….
func (k KV) Lines(width int, p Paint) []string {
	w := k.labelWidth()
	out := make([]string, 0, len(k.rows))
	for _, r := range k.rows {
		for i, value := range r.values {
			label := k.Indent + pad(r.label, w, false) + "  "
			if i > 0 {
				label = k.Indent + strings.Repeat(" ", w+2)
			}
			if width > 0 {
				value = Cut(value, width-ansi.StringWidth(label))
			}
			out = append(out, strings.TrimRight(p.Muted(label)+value, " "))
		}
	}
	return out
}

// Column is a Table's column. On a narrow terminal the column of highest Priority goes first (0: never dropped);
// then Flex columns (else the last) are cut with … down to Min (0: their title's width).
type Column struct {
	Title    string
	Priority int
	Min      int
	Right    bool
	Flex     bool
	// gap: the spaces before the column (0: two); a List's mark column and the column after it have one
	gap int
}

func (c Column) space() int {
	if c.gap > 0 {
		return c.gap
	}
	return 2
}

// Table: columns two spaces apart, widths measured without escapes, the titles muted (none when every title is "").
type Table struct {
	Columns []Column
	Indent  string
	Rows    [][]string
}

func (t *Table) Row(cells ...string) { t.Rows = append(t.Rows, cells) }

// Lines is the table at width (0: unbounded), its header first when it has titles.
func (t Table) Lines(width int, p Paint) []string {
	n := len(t.Columns)
	natural := make([]int, n)
	header := false
	for i, c := range t.Columns {
		natural[i] = ansi.StringWidth(c.Title)
		header = header || c.Title != ""
	}
	for _, row := range t.Rows {
		for i := 0; i < n && i < len(row); i++ {
			natural[i] = max(natural[i], ansi.StringWidth(row[i]))
		}
	}
	shown := make([]bool, n)
	for i := range shown {
		shown[i] = true
	}
	total := func(widths []int) int {
		sum, first := ansi.StringWidth(t.Indent), true
		for i, w := range widths {
			if shown[i] {
				if !first {
					sum += t.Columns[i].space()
				}
				sum += w
				first = false
			}
		}
		return sum
	}
	widths := append([]int(nil), natural...)
	for width > 0 && total(widths) > width {
		drop := -1
		for i, c := range t.Columns {
			if shown[i] && c.Priority > 0 && (drop < 0 || c.Priority >= t.Columns[drop].Priority) {
				drop = i
			}
		}
		if drop < 0 {
			break
		}
		shown[drop] = false
	}
	if width > 0 && total(widths) > width {
		flex := []int{}
		for i, c := range t.Columns {
			if shown[i] && c.Flex {
				flex = append(flex, i)
			}
		}
		if len(flex) == 0 {
			for i := n - 1; i >= 0; i-- {
				if shown[i] {
					flex = []int{i}
					break
				}
			}
		}
		for _, i := range flex {
			over := total(widths) - width
			if over <= 0 {
				break
			}
			least := t.Columns[i].Min
			if least <= 0 {
				least = max(ansi.StringWidth(t.Columns[i].Title), 1)
			}
			widths[i] = max(least, widths[i]-over)
		}
	}
	line := func(cells []string, paint func(string) string) string {
		var b strings.Builder
		b.WriteString(t.Indent)
		last := -1
		for i := range t.Columns {
			if shown[i] {
				last = i
			}
		}
		first := true
		for i, c := range t.Columns {
			if !shown[i] {
				continue
			}
			if !first {
				b.WriteString(strings.Repeat(" ", c.space()))
			}
			first = false
			cell := ""
			if i < len(cells) {
				cell = Cut(cells[i], widths[i])
			}
			if i == last && !c.Right {
				b.WriteString(paint(cell))
				continue
			}
			b.WriteString(paint(pad(cell, widths[i], c.Right)))
		}
		s := strings.TrimRight(b.String(), " ")
		if width > 0 {
			s = Cut(s, width)
		}
		return s
	}
	var out []string
	if header {
		titles := make([]string, n)
		for i, c := range t.Columns {
			titles[i] = c.Title
		}
		out = append(out, line(titles, p.Muted))
	}
	for _, row := range t.Rows {
		out = append(out, line(row, func(s string) string { return s }))
	}
	return out
}

func (t Table) Render(width int, p Paint) string { return joinLines(t.Lines(width, p)) }

// Section is a titled block: the title bold, the body indented two spaces.
func Section(title string, body []string, width int, p Paint) []string {
	out := []string{p.Heading(Cut(title, width))}
	for _, l := range body {
		out = append(out, Cut("  "+l, width))
	}
	return out
}

// Hint is a key and what it does ("↑↓", "move").
type Hint struct{ Keys, Action string }

// Hints is the key line, "↑↓ move · enter choose", the keys bold and the words muted; the last hints go first on a
// narrow terminal.
func Hints(width int, p Paint, hints ...Hint) string {
	for n := len(hints); n > 0; n-- {
		parts := make([]string, n)
		plain := make([]string, n)
		for i, h := range hints[:n] {
			parts[i] = p.Bold(h.Keys) + " " + p.Muted(h.Action)
			plain[i] = h.Keys + " " + h.Action
		}
		if width <= 0 || ansi.StringWidth(strings.Join(plain, " · ")) <= width || n == 1 {
			return Cut(strings.Join(parts, p.Muted(" · ")), width)
		}
	}
	return ""
}

// Rule is a line of ─ across width, in the edge's colour ("" when width is 0 or less): a screen's panes apart.
func Rule(width int, p Paint) string {
	if width <= 0 {
		return ""
	}
	return p.Line(strings.Repeat("─", width))
}

// Spread puts left at the line's start and right at its end (width 0: two spaces apart); when they meet, left is cut
// with … two spaces before right, and when right leaves left no room, the line is left alone, cut.
func Spread(left, right string, width int) string {
	if right == "" {
		return Cut(left, width)
	}
	l, r := ansi.StringWidth(left), ansi.StringWidth(right)
	switch {
	case width <= 0:
		return left + "  " + right
	case l+2+r <= width:
		return left + strings.Repeat(" ", width-l-r) + right
	case width-2-r < 2:
		return Cut(left, width)
	}
	return Cut(left, width-2-r) + "  " + right
}

func joinLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}
