package render

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Renderer struct {
	Color bool
	// Terminal: the output is a terminal. Color is not that test: ABOX_COLOR turns colour on in a pipe, and NO_COLOR
	// turns it off on a terminal. A drawing a script must never read (the badge on abox version) needs both.
	Terminal bool
	Now      func() time.Time
	// Box: the box the output is about; hints then name `abox -b BOX web`, right where the person types.
	Box string
	// BoxIsDefault: Box is the default box, so hints are the shorter `abox web`.
	BoxIsDefault bool
	// Width: the terminal's columns a result's table fits (0: unbounded, as on a pipe).
	Width int
	// Verbose (-v): a result prints its details too.
	Verbose bool
}

func (r *Renderer) Hint(root bool, verb string) string {
	switch {
	case r != nil && r.Box != "":
		return ClientHint(r.Box, r.BoxIsDefault) + verb
	case root:
		return "sudo abox " + verb
	}
	return "abox " + verb
}

func New(color bool, now func() time.Time) *Renderer {
	if now == nil {
		now = time.Now
	}
	return &Renderer{Color: color, Now: now}
}

// ColorEnabled: ABOX_COLOR decides when set; else NO_COLOR, a dumb terminal or non-terminal output turn it off.
func ColorEnabled(getenv func(string) string, isTerminal bool) bool {
	switch strings.ToLower(getenv("ABOX_COLOR")) {
	case "":
	case "0", "no", "false", "off", "never":
		return false
	default:
		return true
	}
	if getenv("NO_COLOR") != "" || getenv("TERM") == "dumb" {
		return false
	}
	return isTerminal
}

func (r *Renderer) paint(code, s string) string {
	if r == nil || !r.Color {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

func (r *Renderer) Bold(s string) string { return r.paint("1", s) }

func (r *Renderer) Age(ts string) string {
	now := time.Now
	if r != nil && r.Now != nil {
		now = r.Now
	}
	return AgeSince(ts, now())
}

// Table: left-aligned columns two spaces apart, none narrower than Min, the last unpadded.
type Table struct {
	Min    []int
	Indent string
	rows   [][]string
}

func (t *Table) Row(cells ...string) {
	t.rows = append(t.rows, cells)
}

func (t *Table) Write(w io.Writer) error {
	columns := 0
	for _, row := range t.rows {
		columns = max(columns, len(row))
	}
	widths := make([]int, columns)
	for i := range widths {
		if i < len(t.Min) {
			widths[i] = t.Min[i]
		}
	}
	for _, row := range t.rows {
		for i, cell := range row {
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	for _, row := range t.rows {
		var line strings.Builder
		line.WriteString(t.Indent)
		for i, cell := range row {
			line.WriteString(cell)
			if i < len(row)-1 {
				line.WriteString(strings.Repeat(" ", widths[i]-utf8.RuneCountInString(cell)))
				line.WriteString("  ")
			}
		}
		if _, err := fmt.Fprintln(w, strings.TrimRight(line.String(), " ")); err != nil {
			return err
		}
	}
	return nil
}

// Count: "1 model", "2 models".
func Count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}
