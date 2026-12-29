package ui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// List is a scrolling list of rows in a Table's columns, one selected (▸, bold): ↑/↓, PgUp/PgDn, Home/End move.
// Empty is said when there is no row (nothing when ""), Footer after the rows.
type List struct {
	Columns []Column
	Height  int // rows shown (0: all)
	Empty   string
	Footer  string
	Paint   Paint
	// MarkBefore: the rows Marked says are marked ● in a one-cell column before column MarkBefore (1 or more; 0: no
	// mark column), one space either side; the column stays when no row is marked, so marking moves nothing.
	MarkBefore int
	Marked     func(row int) bool
	// Unfocused: another part of the screen has the keys; the selected row keeps its ▸, muted, and is not bold.
	Unfocused bool
	rows      [][]string
	sel       int
	top       int
}

// SetRows replaces the rows; the selection stays on its index, within them.
func (l *List) SetRows(rows [][]string) {
	l.rows = rows
	l.Select(l.sel)
}

func (l *List) Rows() [][]string { return l.rows }

// Selected is the selected row's index, -1 when there is none.
func (l *List) Selected() int {
	if len(l.rows) == 0 {
		return -1
	}
	return l.sel
}

// Select moves the selection to row i (kept within the rows) and scrolls to it.
func (l *List) Select(i int) {
	l.sel = max(min(i, len(l.rows)-1), 0)
	if h := l.Height; h > 0 {
		if l.sel < l.top {
			l.top = l.sel
		}
		if l.sel >= l.top+h {
			l.top = l.sel - h + 1
		}
		l.top = max(min(l.top, len(l.rows)-h), 0)
	} else {
		l.top = 0
	}
}

func (l *List) Update(msg tea.Msg) bool {
	k, ok := keyOf(msg)
	if !ok || len(l.rows) == 0 {
		return false
	}
	page := max(l.Height, 1)
	at := l.sel
	switch k.String() {
	case "up", "ctrl+p":
		l.Select(l.sel - 1)
	case "down", "ctrl+n":
		l.Select(l.sel + 1)
	case "pgup":
		l.Select(l.sel - page)
	case "pgdown":
		l.Select(l.sel + page)
	case "home":
		l.Select(0)
	case "end":
		l.Select(len(l.rows) - 1)
	default:
		return false
	}
	return l.sel != at
}

// View: the header, the shown rows (the selected one marked), then what the list says (empty, footer).
func (l *List) View(width int) string {
	mark := l.MarkBefore > 0 && l.MarkBefore <= len(l.Columns)
	tbl := Table{Columns: l.Columns, Indent: "  "}
	if mark {
		tbl.Columns = withMark(l.Columns, l.MarkBefore)
	}
	end := len(l.rows)
	if l.Height > 0 {
		end = min(l.top+l.Height, len(l.rows))
	}
	for i := l.top; i < end; i++ {
		row := slices.Clone(l.rows[i])
		if mark {
			glyph := " "
			if l.Marked != nil && l.Marked(i) {
				glyph = l.Paint.Accent("●")
			}
			row = slices.Insert(row, min(l.MarkBefore, len(row)), glyph)
		}
		if i == l.sel && !l.Unfocused {
			for j, cell := range row {
				row[j] = l.Paint.Bold(cell)
			}
		}
		tbl.Rows = append(tbl.Rows, row)
	}
	lines := tbl.Lines(width, l.Paint)
	if at := l.sel - l.top; len(l.rows) > 0 && at >= 0 && at < end-l.top {
		i := at
		if l.hasTitles() {
			i++
		}
		cursor := l.Paint.Accent("▸")
		if l.Unfocused {
			cursor = l.Paint.Muted("▸")
		}
		lines[i] = cursor + " " + strings.TrimPrefix(lines[i], "  ")
	}
	switch {
	case len(l.rows) == 0:
		if l.Empty != "" {
			lines = append(lines, Cut("  "+l.Paint.Muted(l.Empty), width))
		}
	case l.Footer != "":
		lines = append(lines, Cut("  "+l.Paint.Muted(l.Footer), width))
	}
	return strings.Join(lines, "\n")
}

// withMark: the columns with the mark's before column at, one space either side of it.
func withMark(columns []Column, at int) []Column {
	out := slices.Insert(slices.Clone(columns), at, Column{gap: 1})
	out[at+1].gap = 1
	return out
}

func (l *List) hasTitles() bool {
	for _, c := range l.Columns {
		if c.Title != "" {
			return true
		}
	}
	return false
}
