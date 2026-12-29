package askcmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// drawing draws the answer as it comes: on a terminal each Markdown block once the next begins
// (ui.MarkdownStream: what Markdown draws of the whole), without one the text as it comes; under --json nothing (the
// answer is drawn at the end). first runs before the first line is written (the spinner ends).
type drawing struct {
	on    bool
	first func()
	md    *ui.MarkdownStream
	out   io.Writer
	last  byte
	err   error
}

func newDrawing(e *cli.Env, width int, first func()) *drawing {
	d := &drawing{on: !e.JSON, first: first}
	if !d.on {
		return d
	}
	if e.OutTTY {
		w, p := e.PaintOut()
		d.md = ui.NewMarkdownStream(&firstWrite{w: w, first: first}, width, !p.Plain)
		return d
	}
	d.out = &firstWrite{w: e.Out, first: first}
	return d
}

// piece draws the next piece; a write that fails is kept and drawing stops (the answer is still whole).
func (d *drawing) piece(text string) {
	if !d.on || d.err != nil || text == "" {
		return
	}
	if d.md != nil {
		d.err = d.md.Add(text)
		return
	}
	text = plainText(text)
	if text == "" {
		return
	}
	_, d.err = io.WriteString(d.out, text)
	d.last = text[len(text)-1]
}

// end draws the rest: the last blocks, or the line's end.
func (d *drawing) end() {
	switch {
	case !d.on || d.err != nil:
	case d.md != nil:
		d.err = d.md.End()
	case d.last != 0 && d.last != '\n':
		_, d.err = io.WriteString(d.out, "\n")
	}
}

// cut ends the text drawn as it came of an answer that failed or was cancelled midway on a line of its own (the blocks
// drawn on a terminal end their lines).
func (d *drawing) cut() {
	switch {
	case !d.on || d.err != nil:
	case d.md == nil && d.last != 0 && d.last != '\n':
		_, d.err = io.WriteString(d.out, "\n")
	}
}

// firstWrite runs first before its first write.
type firstWrite struct {
	w     io.Writer
	first func()
}

func (f *firstWrite) Write(p []byte) (int, error) {
	if f.first != nil {
		f.first()
		f.first = nil
	}
	return f.w.Write(p)
}

// plainText: a piece of the answer for an output that is not a terminal, with no control character but the line feed
// and the tab (the box's mask strips them too), a bidirectional control drawn "?".
func plainText(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case (r < 0x20 && r != '\t' && r != '\n') || (r >= 0x7f && r <= 0x9f):
			return -1
		case render.InvisibleControl(r):
			return '?'
		}
		return r
	}, s)
}

// result: the answer the lines carried, else the box's error, else err (ssh's, sudo's or the box's own words).
func (l *eventLines) result(err error) (*ops.AskAnswer, error) {
	switch {
	case l.bad || l.final == nil || !l.final.OK && l.final.Error == nil:
		if err != nil {
			return nil, err
		}
		return nil, errors.New("the box's answer is not what this client expects. Run abox update to bring both to the same release")
	case !l.final.OK:
		return nil, errors.New(l.final.Error.Detail)
	case l.answer == nil:
		return nil, errors.New("the box's answer is not what this client expects. Run abox update to bring both to the same release")
	}
	return l.answer, nil
}

// eventLines reads the stream's lines as they come: an event ({"id","event"}: a piece, then the answer), a beat, the
// final line ({"id","ok",...}). A line of another form, or one longer than lineMax, makes it bad.
type eventLines struct {
	piece  func(string)
	buf    []byte
	answer *ops.AskAnswer
	final  *streamFinal
	bad    bool
}

type streamFinal struct {
	OK    bool             `json:"ok"`
	Error *ops.AnswerError `json:"error"`
}

// eventLineMax: the longest line read (the answer's event: 64 KiB of text, JSON-escaped).
const eventLineMax = 1 << 20

func (l *eventLines) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			break
		}
		l.line(l.buf[:i])
		l.buf = l.buf[i+1:]
	}
	if len(l.buf) > eventLineMax {
		l.bad, l.buf = true, nil
	}
	return len(p), nil
}

// flush reads a last line without its end.
func (l *eventLines) flush() {
	if len(bytes.TrimSpace(l.buf)) > 0 {
		l.line(l.buf)
	}
	l.buf = nil
}

func (l *eventLines) line(raw []byte) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || l.bad {
		return
	}
	var v struct {
		Event *ops.AskEvent    `json:"event"`
		Beat  bool             `json:"beat"`
		OK    *bool            `json:"ok"`
		Error *ops.AnswerError `json:"error"`
	}
	switch err := json.Unmarshal(raw, &v); {
	case err != nil || l.final != nil:
		l.bad = true
	case v.Beat:
	case v.Event != nil && v.Event.Answer != nil:
		l.answer = v.Event.Answer
	case v.Event != nil:
		l.piece(v.Event.Delta)
	case v.OK != nil:
		l.final = &streamFinal{OK: *v.OK, Error: v.Error}
	default:
		l.bad = true
	}
}
