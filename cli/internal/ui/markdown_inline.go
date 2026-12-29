package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Markdown's inline text: runs in a style, the words wrapping moves, the spans' parser.

// mdStyle is a run's look: bold, italic, inline code (dim).
type mdStyle uint8

const (
	stBold mdStyle = 1 << iota
	stItalic
	stCode
)

// mdRun is text in one style.
type mdRun struct {
	text  string
	style mdStyle
}

// mdWord is what wrapping moves as one: runs with no space between them.
type mdWord []mdRun

func (w mdWord) width() int {
	n := 0
	for _, r := range w {
		n += ansi.StringWidth(r.text)
	}
	return n
}

// draw: the word's runs, each in its style when color (its own codes, then a reset: spans never leak).
func (w mdWord) draw(color bool) string {
	var b strings.Builder
	for _, r := range w {
		if !color || r.style == 0 {
			b.WriteString(r.text)
			continue
		}
		var codes []string
		if r.style&stBold != 0 {
			codes = append(codes, "1")
		}
		if r.style&stCode != 0 {
			codes = append(codes, "2")
		}
		if r.style&stItalic != 0 {
			codes = append(codes, "3")
		}
		b.WriteString("\x1b[" + strings.Join(codes, ";") + "m" + r.text + "\x1b[0m")
	}
	return b.String()
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }

// mdWords splits runs at their spaces; an inline code span is never split.
func mdWords(runs []mdRun) []mdWord {
	var out []mdWord
	var cur mdWord
	for _, r := range runs {
		if r.style&stCode != 0 {
			cur = append(cur, r)
			continue
		}
		start := 0
		for i := 0; i <= len(r.text); i++ {
			if i < len(r.text) && !isSpace(r.text[i]) {
				continue
			}
			if i > start {
				cur = append(cur, mdRun{r.text[start:i], r.style})
			}
			if i < len(r.text) && len(cur) > 0 {
				out = append(out, cur)
				cur = nil
			}
			start = i + 1
		}
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

const mdPunct = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

// parseInline: text's runs in base's style and its own spans': code spans kept as written, **bold**, *em* and _em_
// (a marker that opens no span, or closes none, stays text, as does __), links and images as "text (url)", backslash
// escapes.
func parseInline(text string, base mdStyle) []mdRun {
	p := inlineParser{s: text, base: base}
	p.parse()
	return p.out
}

type inlineParser struct {
	s    string
	base mdStyle
	open mdStyle // the spans the text opened
	em   byte    // the marker that opened the italic span
	buf  strings.Builder
	out  []mdRun
}

func (p *inlineParser) style() mdStyle { return p.base | p.open }

func (p *inlineParser) flush() {
	if p.buf.Len() > 0 {
		p.out = append(p.out, mdRun{p.buf.String(), p.style()})
		p.buf.Reset()
	}
}

func (p *inlineParser) parse() {
	s := p.s
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && strings.IndexByte(mdPunct, s[i+1]) >= 0:
			p.buf.WriteByte(s[i+1])
			i += 2
		case c == '`':
			n := len(s[i:]) - len(strings.TrimLeft(s[i:], "`"))
			end := closingTicks(s, i+n, n)
			if end < 0 {
				p.buf.WriteString(s[i : i+n])
				i += n
				continue
			}
			code := s[i+n : end]
			if len(code) >= 2 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.TrimSpace(code) != "" {
				code = code[1 : len(code)-1]
			}
			p.flush()
			p.out = append(p.out, mdRun{code, p.style() | stCode})
			i = end + n
		case c == '[' || (c == '!' && i+1 < len(s) && s[i+1] == '['):
			at := i
			if c == '!' {
				at++
			}
			text, url, n, ok := link(s[at:])
			if !ok {
				p.buf.WriteByte(c)
				i++
				continue
			}
			p.flush()
			switch {
			case url == "":
				p.out = append(p.out, parseInline(text, p.style())...)
			case text == "" || text == url:
				p.out = append(p.out, mdRun{url, p.style()})
			default:
				p.out = append(p.out, parseInline(text, p.style())...)
				p.out = append(p.out, mdRun{" (" + url + ")", p.style()})
			}
			i = at + n
		case strings.HasPrefix(s[i:], "__"): // no strong underscore: __init__ stays text
			p.buf.WriteString("__")
			i += 2
		case strings.HasPrefix(s[i:], "**"):
			if !p.toggle(stBold, "**", i) {
				p.buf.WriteString("**")
			}
			i += 2
		case c == '*' || c == '_':
			if !p.toggle(stItalic, s[i:i+1], i) {
				p.buf.WriteByte(c)
			}
			i++
		default:
			p.buf.WriteByte(c)
			i++
		}
	}
	p.flush()
}

// toggle closes the span marker (at s[i]) opened, or opens one when a closing marker follows; false: it is text.
func (p *inlineParser) toggle(flag mdStyle, marker string, i int) bool {
	if p.open&flag != 0 {
		if (flag == stItalic && p.em != marker[0]) || !closes(p.s, i, len(marker), marker[0]) {
			return false
		}
		p.flush()
		p.open &^= flag
		return true
	}
	if !opens(p.s, i, len(marker), marker[0]) || !closerAfter(p.s, i+len(marker), marker) {
		return false
	}
	p.flush()
	p.open |= flag
	if flag == stItalic {
		p.em = marker[0]
	}
	return true
}

func wordByte(c byte) bool {
	return c >= 0x80 || c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// opens: a marker before a non-space (an underscore not inside a word: snake_case stays text).
func opens(s string, i, n int, ch byte) bool {
	if i+n >= len(s) || isSpace(s[i+n]) {
		return false
	}
	return ch != '_' || i == 0 || !wordByte(s[i-1])
}

// closes: a marker after a non-space (an underscore not inside a word).
func closes(s string, i, n int, ch byte) bool {
	if i == 0 || isSpace(s[i-1]) {
		return false
	}
	return ch != '_' || i+n >= len(s) || !wordByte(s[i+n])
}

func closerAfter(s string, from int, marker string) bool {
	for j := from; j < len(s); {
		k := strings.Index(s[j:], marker)
		if k < 0 {
			return false
		}
		if closes(s, j+k, len(marker), marker[0]) {
			return true
		}
		j += k + 1
	}
	return false
}

// closingTicks: where the run of exactly n backticks closing a code span starts, -1 when none does.
func closingTicks(s string, from, n int) int {
	for j := from; j < len(s); {
		k := strings.IndexByte(s[j:], '`')
		if k < 0 {
			return -1
		}
		k += j
		m := len(s[k:]) - len(strings.TrimLeft(s[k:], "`"))
		if m == n {
			return k
		}
		j = k + m
	}
	return -1
}

// link reads [text](url "title") at the start of s: its text, its url, the bytes it takes; ok false when s holds none.
func link(s string) (text, url string, n int, ok bool) {
	close := matching(s, 0, '[', ']')
	if close < 0 || close+1 >= len(s) || s[close+1] != '(' {
		return "", "", 0, false
	}
	end := matching(s, close+1, '(', ')')
	if end < 0 {
		return "", "", 0, false
	}
	url = strings.TrimSpace(s[close+2 : end])
	if sp := strings.IndexAny(url, " \t"); sp >= 0 {
		url = url[:sp]
	}
	return s[1:close], strings.Trim(url, "<>"), end + 1, true
}

// matching: the index of the bracket closing the one at s[at], nested pairs and escapes skipped; -1 when none does.
func matching(s string, at int, open, close byte) int {
	depth := 0
	for i := at; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case open:
			depth++
		case close:
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}
