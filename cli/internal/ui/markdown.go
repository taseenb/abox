package ui

import (
	"io"
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/taseenb/abox/cli/internal/render"
)

// Markdown writes text, Markdown, for a terminal width columns wide (0: 80): ATX headings bold with a blank line
// around, lists nested by their indentation and wrapped with a hanging indent, fenced code kept verbatim (indented 2,
// never wrapped), inline code kept (dim), **bold**, *em* and _em_ (bold and italic, their markers removed either way),
// links as "text (url)", paragraphs wrapped, block quotes behind "│ ", tables as written, anything else as text. No
// escape sequence or control character of text reaches w; colour only when color is set (the caller's choice: a
// terminal and no NO_COLOR).
func Markdown(w io.Writer, text string, width int, color bool) error {
	if width <= 0 {
		width = 80
	}
	lines := renderBlocks(parseBlocks(strings.Split(sanitize(text), "\n")), width, color)
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return nil
	}
	_, err := io.WriteString(w, strings.Join(lines, "\n")+"\n")
	return err
}

// sanitize drops every escape sequence and every control character but the line feed and the tab, line by line (a
// stray escape never takes the next line's first character); a bidirectional control is drawn "?" (render.Clean's).
func sanitize(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = strings.Map(func(r rune) rune {
			switch {
			case (r < 0x20 && r != '\t') || (r >= 0x7f && r <= 0x9f):
				return -1
			case render.InvisibleControl(r):
				return '?'
			}
			return r
		}, ansi.Strip(l))
	}
	return strings.Join(lines, "\n")
}

type blockKind int

const (
	bPara blockKind = iota
	bHeading
	bCode
	bQuote
	bTable
	bRule
	bItem
	bItemPara // a further paragraph of a list item
)

// mdBlock is one block of the text: its words (a paragraph, a heading, an item) or its lines as written (code, a
// quote's inside, a table, a rule).
type mdBlock struct {
	kind   blockKind
	text   []string
	lines  []string
	marker string // an item's marker as drawn
	depth  int    // an item's nesting
	hang   int    // the columns an item's text (and its paragraphs and code) start at
	spaced bool   // a blank line before it in the text
}

var (
	mdFence    = regexp.MustCompile("^( *)(```+|~~~+)")
	mdHeading  = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$`)
	mdItem     = regexp.MustCompile(`^( *)([-*+]|[0-9]{1,9}[.)])(?:([ \t]+)(.*))?$`)
	mdRule     = regexp.MustCompile(`^ {0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	mdQuote    = regexp.MustCompile(`^ {0,3}> ?(.*)$`)
	mdTableSep = regexp.MustCompile(`^ *\|? *:?-+:? *(\| *:?-+:? *)*\|? *$`)
)

// parseBlocks splits lines into blocks. A list item's marker column decides its depth (deeper than the item before
// it: nested); a line after the item without a blank line goes on its text, an indented paragraph after a blank line
// is the item's too.
func parseBlocks(lines []string) []mdBlock {
	var out []mdBlock
	var cur *mdBlock // the paragraph or item a following line goes on
	var stack []int  // the open lists' marker columns, outermost first
	content, hang := -1, 0
	blank := false
	endList := func() { stack, content = nil, -1 }
	add := func(b mdBlock) *mdBlock {
		out = append(out, b)
		return &out[len(out)-1]
	}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		indent := len(line) - len(strings.TrimLeft(line, " "))
		inList := content >= 0
		if strings.TrimSpace(line) == "" {
			cur, blank = nil, true
			continue
		}
		start := cur == nil || blank
		switch {
		case mdFence.MatchString(line):
			if inList && indent < content {
				endList()
			}
			b := mdBlock{kind: bCode, hang: 2}
			if content >= 0 {
				b.hang = hang + 2
			}
			b.lines, i = fenced(lines, i)
			add(b)
			cur = nil
		case mdHeading.MatchString(line):
			endList()
			if title := mdHeading.FindStringSubmatch(line)[2]; title != "" {
				add(mdBlock{kind: bHeading, text: []string{title}})
			}
			cur = nil
		case mdRule.MatchString(line):
			endList()
			add(mdBlock{kind: bRule, lines: []string{strings.TrimSpace(line)}})
			cur = nil
		case mdQuote.MatchString(line):
			endList()
			b := mdBlock{kind: bQuote}
			for ; i < len(lines) && mdQuote.MatchString(lines[i]); i++ {
				b.lines = append(b.lines, mdQuote.FindStringSubmatch(lines[i])[1])
			}
			i--
			add(b)
			cur = nil
		case isTable(lines, i):
			endList()
			b := mdBlock{kind: bTable}
			for ; i < len(lines) && strings.Contains(lines[i], "|") && strings.TrimSpace(lines[i]) != ""; i++ {
				b.lines = append(b.lines, lines[i])
			}
			i--
			add(b)
			cur = nil
		case mdItem.MatchString(line):
			for len(stack) > 0 && stack[len(stack)-1] > indent {
				stack = stack[:len(stack)-1]
			}
			if len(stack) == 0 || stack[len(stack)-1] < indent {
				stack = append(stack, indent)
			}
			sub := mdItem.FindStringSubmatch(line)
			b := mdBlock{kind: bItem, marker: sub[2], depth: len(stack) - 1, text: []string{sub[4]}, spaced: blank}
			if b.marker == "-" || b.marker == "*" || b.marker == "+" {
				b.marker = "-"
			}
			b.hang = 2*b.depth + ansi.StringWidth(b.marker) + 1
			content, hang = indent+len(sub[2])+max(len(sub[3]), 1), b.hang
			cur = add(b)
		case !start:
			cur.text = append(cur.text, strings.TrimSpace(line))
		case inList && indent >= content:
			cur = add(mdBlock{kind: bItemPara, hang: hang, text: []string{strings.TrimSpace(line)}})
		default:
			endList()
			cur = add(mdBlock{kind: bPara, text: []string{strings.TrimSpace(line)}})
		}
		blank = false
	}
	return out
}

// fenced: the code block opened at lines[i], its lines without the fence's indentation, and the index of its last line
// (the closing fence, or the text's last line when it has none).
func fenced(lines []string, i int) ([]string, int) {
	open := mdFence.FindStringSubmatch(lines[i])
	indent, fence := len(open[1]), open[2]
	var code []string
	for i++; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, fence) && strings.Trim(t, fence[:1]) == "" {
			return code, i
		}
		l := lines[i]
		cut := 0
		for cut < indent && cut < len(l) && l[cut] == ' ' {
			cut++
		}
		code = append(code, l[cut:])
	}
	for len(code) > 0 && strings.TrimSpace(code[len(code)-1]) == "" {
		code = code[:len(code)-1]
	}
	return code, i
}

// isTable: a line that starts with a pipe, or one with a pipe over a delimiter row (a|b over ---|---).
func isTable(lines []string, i int) bool {
	if strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
		return true
	}
	return strings.Contains(lines[i], "|") && i+1 < len(lines) && strings.Contains(lines[i+1], "|") &&
		strings.Contains(lines[i+1], "-") && mdTableSep.MatchString(lines[i+1])
}

// quoteMax: the quotes drawn in quotes at most; a deeper one's lines are drawn as text (each level parses its lines
// again: no deeper, no slower).
const quoteMax = 8

// renderBlocks draws the blocks, a blank line between two (between two items only when the text has one).
func renderBlocks(blocks []mdBlock, width int, color bool) []string {
	return renderAt(blocks, width, color, 0)
}

// renderAt: renderBlocks inside quotes quotes.
func renderAt(blocks []mdBlock, width int, color bool, quotes int) []string {
	var out []string
	for i, b := range blocks {
		if i > 0 && !(b.kind == bItem && blocks[i-1].kind == bItem && !b.spaced) {
			out = append(out, "")
		}
		var lines []string
		switch b.kind {
		case bPara:
			lines = fill(strings.Join(b.text, " "), width, "", 0, 0, color)
		case bHeading:
			lines = fill(strings.Join(b.text, " "), width, "", 0, stBold, color)
		case bItem:
			marker := b.marker
			if marker == "-" && color {
				marker = "•"
			}
			lines = fill(strings.Join(b.text, " "), width, strings.Repeat("  ", b.depth)+marker+" ", b.hang, 0, color)
		case bItemPara:
			lines = fill(strings.Join(b.text, " "), width, strings.Repeat(" ", b.hang), b.hang, 0, color)
		case bCode:
			for _, l := range b.lines {
				lines = append(lines, strings.Repeat(" ", b.hang)+l)
			}
		case bQuote:
			inner := b.lines
			if quotes+1 < quoteMax {
				inner = renderAt(parseBlocks(b.lines), max(width-2, 10), color, quotes+1)
			}
			for _, l := range inner {
				lines = append(lines, "│ "+l)
			}
		default: // a table, a rule: as written
			lines = b.lines
		}
		for _, l := range lines {
			out = append(out, strings.TrimRight(l, " \t"))
		}
	}
	return out
}

// fill wraps text's words to width: the first line behind prefix, the others behind hang spaces (a word wider than the
// line stays whole on a line of its own).
func fill(text string, width int, prefix string, hang int, style mdStyle, color bool) []string {
	words := mdWords(parseInline(text, style))
	avail := max(width-hang, 10)
	var out []string
	var line []mdWord
	used := 0
	flush := func() {
		lead := prefix
		if len(out) > 0 {
			lead = strings.Repeat(" ", hang)
		}
		parts := make([]string, len(line))
		for i, w := range line {
			parts[i] = w.draw(color)
		}
		out = append(out, lead+strings.Join(parts, " "))
		line, used = nil, 0
	}
	for _, w := range words {
		n := w.width()
		if len(line) > 0 && used+1+n > avail {
			flush()
		}
		if len(line) > 0 {
			used++
		}
		line = append(line, w)
		used += n
	}
	if len(line) > 0 || len(out) == 0 {
		flush()
	}
	return out
}
