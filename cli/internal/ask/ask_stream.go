package ask

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/mask"
)

// The harness's ask_stream (agent-harness@1 revision 2): the answer as server-sent events, masked by the box as it
// comes (mask.Stream: a shape is masked however the text is cut) and cut at TextMax with the contract's note, which
// closes the request and so ends the model's turn. A harness built for revision 1 answers 404 (ErrNoStream): Answer
// asks POST /ask then, and sends its text through the same mask and cut.

// ErrNoStream: the harness has no ask_stream (one built for revision 1).
var ErrNoStream = errors.New("the harness has no ask_stream")

// CutNote ends an answer cut at TextMax: the contract's (ask.ts CUT_NOTE).
const CutNote = "\n\n(the answer was cut at 64 KiB)"

const (
	// streamLineMax: the longest line of the stream read (a delta's data: a piece of text, JSON-escaped).
	streamLineMax = 1 << 20
	// streamMax: the most of a stream read (the cut at TextMax ends a normal one far sooner).
	streamMax = 8 << 20
)

// Pieces masks an answer's text as it comes and gives each masked piece to Emit, leading spaces left out; past TextMax
// bytes (the note's included) it cuts the piece at a character, gives the note and is cut: the rest is not read. The
// text the mask holds (a line not ended, a PEM block, KEY= lines) counts too: once more than TextMax bytes have come,
// the rest is masked whole and the answer cut there, so a hold never keeps the request open past the cut.
type Pieces struct {
	Emit func(piece string)
	mask mask.Stream
	text strings.Builder
	in   int // the bytes taken, held ones included
	cut  bool
}

// Add takes the harness's next text; false once the answer is cut.
func (p *Pieces) Add(text string) bool {
	if p.cut {
		return false
	}
	p.in += len(text)
	p.send(p.mask.Push(text))
	if !p.cut && p.in > TextMax {
		p.send(p.mask.End())
		if !p.cut { // masked, the text came under the limit: it was cut all the same
			p.cut = true
			p.text.WriteString(CutNote)
			if p.Emit != nil {
				p.Emit(CutNote)
			}
		}
	}
	return !p.cut
}

// End gives the masked rest.
func (p *Pieces) End() {
	if !p.cut {
		p.send(p.mask.End())
	}
}

// Text is the answer given so far, whole and trimmed (the note last when cut).
func (p *Pieces) Text() string { return strings.TrimSpace(p.text.String()) }

func (p *Pieces) send(m string) {
	if p.text.Len() == 0 {
		m = strings.TrimLeftFunc(m, unicode.IsSpace)
	}
	if m == "" {
		return
	}
	if limit := TextMax - len(CutNote); p.text.Len()+len(m) > limit {
		k := limit - p.text.Len()
		for k > 0 && !utf8.RuneStart(m[k]) {
			k--
		}
		m, p.cut = m[:k]+CutNote, true
	}
	p.text.WriteString(m)
	if p.Emit != nil {
		p.Emit(m)
	}
}

// Answer asks the question, its answer's masked pieces given to emit as they come (Pieces): by ask_stream, else (a
// harness built for revision 1) by POST /ask, its text through the same mask and cut. The Answer's text is the pieces
// whole, trimmed; its errors are Ask's.
func (h Harness) Answer(ctx context.Context, req Request, emit func(piece string)) (Answer, error) {
	p := &Pieces{Emit: emit}
	a, err := h.AskStream(ctx, req, p)
	if !errors.Is(err, ErrNoStream) {
		return a, err
	}
	if a, err = h.Ask(ctx, req); err != nil {
		return Answer{}, err
	}
	p.Add(a.Text)
	p.End()
	a.Text = p.Text()
	return a, nil
}

// AskStream asks the question as ask_stream, each delta's text through p; ErrNoStream when the harness has none (its
// revision 1, or its answer 404). A cut answer closes the request (the harness ends the model's turn): its cost is not
// known, so it is unpriced. ctx's end closes the request too.
func (h Harness) AskStream(ctx context.Context, req Request, p *Pieces) (Answer, error) {
	if h.Revision == 1 {
		return Answer{}, ErrNoStream
	}
	ctx, cancel := context.WithTimeout(ctx, HarnessWait)
	defer cancel()
	res, err := h.post(ctx, "/ask/stream", req, "text/event-stream")
	if err != nil {
		return Answer{}, err
	}
	defer func() { _ = res.Body.Close() }()
	switch media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type")); {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMethodNotAllowed:
		// the operation never answers 404: a harness without it (revision 1) answers an unknown route so
		return Answer{}, ErrNoStream
	case res.StatusCode != http.StatusOK:
		data, err := io.ReadAll(io.LimitReader(res.Body, answerMax+1))
		if err != nil && errors.Is(ctx.Err(), context.Canceled) {
			return Answer{}, ctx.Err()
		}
		return Answer{}, harnessError(res.StatusCode, data, req)
	case media != "text/event-stream":
		return Answer{}, fmt.Errorf("the harness %s's answer is not a stream of events (%s)", h.ID, media)
	}
	r := bufio.NewReaderSize(io.LimitReader(res.Body, streamMax), 64<<10)
	var name string
	var data []string
	for {
		line, err := streamLine(r)
		switch {
		case err != nil && errors.Is(ctx.Err(), context.Canceled):
			return Answer{}, ctx.Err()
		case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
			return Answer{}, fmt.Errorf("the harness %s gave no answer in %d s. Run sudo abox doctor to check that it runs", h.ID, int(HarnessWait.Seconds()))
		case errors.Is(err, errLineTooLong):
			return Answer{}, fmt.Errorf("the harness %s's stream has a line longer than %d bytes", h.ID, streamLineMax)
		case err != nil:
			return Answer{}, fmt.Errorf("the harness %s's answer was cut short: %v", h.ID, err)
		case strings.HasPrefix(line, "event:"):
			name = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			continue
		case line != "":
			continue // a comment (":") or a field abox does not read
		case name == "" && data == nil:
			continue
		}
		event, body := name, []byte(strings.Join(data, "\n"))
		name, data = "", nil
		switch event {
		case "delta":
			var d struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(body, &d); err != nil {
				return Answer{}, fmt.Errorf("the harness %s's delta does not have the expected form: %v", h.ID, err)
			}
			if !p.Add(d.Text) {
				// cut: the request closes as this answers, and the harness ends the model's turn
				return Answer{Text: p.Text(), Model: req.Model, Unpriced: true}, nil
			}
		case "answer":
			var a Answer
			if err := json.Unmarshal(body, &a); err != nil {
				return Answer{}, fmt.Errorf("the harness %s's answer does not have the expected form: %v", h.ID, err)
			}
			p.End()
			switch {
			case a.Model == "" || !box.ValidModelRef(a.Model):
				return Answer{}, fmt.Errorf("the harness %s's answer does not name the model that answered", h.ID)
			case math.IsNaN(a.CostUSD) || math.IsInf(a.CostUSD, 0) || a.CostUSD < 0:
				return Answer{}, fmt.Errorf("the harness %s's answer has no valid cost", h.ID)
			case p.Text() == "":
				return Answer{}, &Failure{"the model gave an empty answer: ask again"}
			case a.Unpriced:
				a.CostUSD = 0
			}
			a.Text = p.Text()
			return a, nil
		case "error":
			var b errorBody
			if json.Unmarshal(body, &b) != nil || strings.TrimSpace(b.Error) == "" {
				return Answer{}, fmt.Errorf("the harness %s's stream ended with an error it did not say", h.ID)
			}
			return Answer{}, harnessError(http.StatusOK, body, req)
		}
		// another event: one abox does not read
	}
}

var errLineTooLong = errors.New("a line too long")

// streamLine reads one line of the stream, without its end (\n, \r\n or \r): at most streamLineMax bytes.
func streamLine(r *bufio.Reader) (string, error) {
	var b strings.Builder
	for {
		chunk, err := r.ReadSlice('\n')
		if b.Len()+len(chunk) > streamLineMax+2 {
			return "", errLineTooLong
		}
		b.Write(chunk)
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case err != nil:
			return "", err
		}
		return strings.TrimRight(b.String(), "\r\n"), nil
	}
}
