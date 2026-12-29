package ui

import (
	"io"
	"strings"
)

// MarkdownStream draws Markdown that comes in pieces (an answer as its model writes it): each block (a paragraph, an
// item, a fenced block, a heading: parseBlocks's) once the next has begun, the rest at End. What it draws, joined, is
// Markdown's drawing of the whole text: a block that has ended never changes (parseBlocks looks one line ahead, and
// that line is the last block's), so each time the lines of the blocks that have ended are drawn again and only those
// not yet written are written.
type MarkdownStream struct {
	w     io.Writer
	width int
	color bool
	text  strings.Builder
	drawn int // the lines written
}

// NewMarkdownStream draws on w, as Markdown(w, text, width, color) would.
func NewMarkdownStream(w io.Writer, width int, color bool) *MarkdownStream {
	if width <= 0 {
		width = 80
	}
	return &MarkdownStream{w: w, width: width, color: color}
}

// Add takes the next piece and draws the blocks that have ended.
func (m *MarkdownStream) Add(piece string) error {
	m.text.WriteString(piece)
	text := m.text.String()
	end := strings.LastIndexByte(text, '\n')
	if end < 0 {
		return nil
	}
	blocks := parseBlocks(strings.Split(sanitize(text[:end]), "\n"))
	if len(blocks) < 2 {
		return nil
	}
	return m.write(renderBlocks(blocks[:len(blocks)-1], m.width, m.color))
}

// End draws the rest: the whole text is known.
func (m *MarkdownStream) End() error {
	lines := renderBlocks(parseBlocks(strings.Split(sanitize(m.text.String()), "\n")), m.width, m.color)
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return m.write(lines)
}

func (m *MarkdownStream) write(lines []string) error {
	if len(lines) <= m.drawn {
		return nil
	}
	_, err := io.WriteString(m.w, strings.Join(lines[m.drawn:], "\n")+"\n")
	m.drawn = len(lines)
	return err
}
