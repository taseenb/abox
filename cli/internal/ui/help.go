package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Help is the keys' overlay: a framed block of key and action lines (Overlay draws it over a screen).
type Help struct {
	Title string
	Keys  []Hint
	Paint Paint
}

// View is the framed block, at most width wide.
func (h *Help) View(width int) string {
	var kv KV
	for _, k := range h.Keys {
		kv.Add(k.Keys, k.Action)
	}
	keys := 0
	for _, k := range h.Keys {
		keys = max(keys, ansi.StringWidth(k.Keys))
	}
	inner := ansi.StringWidth(h.Title) + 2
	for _, k := range h.Keys {
		inner = max(inner, keys+2+ansi.StringWidth(k.Action))
	}
	if width > 0 {
		inner = min(inner, width-4)
	}
	if inner < 1 {
		return ""
	}
	title := Cut(h.Title, inner)
	lines := []string{h.Paint.Line("╭─") + h.Paint.Bold(title) + h.Paint.Line(strings.Repeat("─", max(inner-ansi.StringWidth(title), 0))+"─╮")}
	for _, l := range kv.Lines(inner, h.Paint) {
		lines = append(lines, h.Paint.Line("│ ")+pad(l, inner, false)+h.Paint.Line(" │"))
	}
	lines = append(lines, h.Paint.Line("╰"+strings.Repeat("─", inner+2)+"╯"))
	return strings.Join(lines, "\n")
}

// Overlay draws top over base, centred, both at width; base's lines show around it.
func Overlay(base, top string, width int) string {
	b, t := strings.Split(base, "\n"), strings.Split(top, "\n")
	tw := 0
	for _, l := range t {
		tw = max(tw, ansi.StringWidth(l))
	}
	x := max((width-tw)/2, 0)
	y := max((len(b)-len(t))/2, 0)
	for len(b) < y+len(t) {
		b = append(b, "")
	}
	for i, l := range t {
		line := b[y+i]
		left := ansi.Truncate(line, x, "")
		left += strings.Repeat(" ", x-ansi.StringWidth(left))
		right := ""
		if ansi.StringWidth(line) > x+tw {
			right = ansi.TruncateLeft(line, x+tw, "")
		}
		b[y+i] = left + pad(l, tw, false) + right
	}
	return strings.Join(b, "\n")
}
