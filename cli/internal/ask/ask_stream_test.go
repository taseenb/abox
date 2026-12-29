package ask_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/ask"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/mask"
)

// fakeStream answers POST /ask/stream with its events (each written and flushed in turn), or with status and body when
// status is not 200; POST /ask with ask's JSON. It keeps the paths asked and whether a stream's request closed early.
type fakeStream struct {
	status int
	body   string
	events []string
	more   func(w io.Writer) bool // after the events: writes until it answers false or the request ends
	ask    string
	seen   []string
	closed chan struct{}
}

func sse(name, data string) string { return "event: " + name + "\ndata: " + data + "\n\n" }

func delta(text string) string { return sse("delta", fmt.Sprintf(`{"text":%q}`, text)) }

func (f *fakeStream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.ReadAll(r.Body)
	f.seen = append(f.seen, r.Method+" "+r.URL.Path+" "+r.Header.Get("Accept"))
	if r.URL.Path == "/ask" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, f.ask)
		return
	}
	if f.status != 0 && f.status != http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, f.body)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	for _, e := range f.events {
		_, _ = io.WriteString(w, e)
		w.(http.Flusher).Flush()
	}
	for f.more != nil && r.Context().Err() == nil && f.more(w) {
		w.(http.Flusher).Flush()
	}
	if f.closed != nil {
		select {
		case <-r.Context().Done():
			close(f.closed)
		case <-time.After(5 * time.Second):
		}
	}
}

func serveStream(t *testing.T, f *fakeStream) ask.Harness {
	t.Helper()
	sock := filepath.Join(contracttest.ShortDir(t), "h.sock")
	contracttest.Serve(t, sock, f)
	return ask.Harness{ID: "h", Socket: sock}
}

const answered = `{"model":"acme/big#high","costUSD":0.0123,"unpriced":false}`

func TestTheHarnessStreamsTheAnswer(t *testing.T) {
	f := &fakeStream{events: []string{": a comment\n\n", delta("  \n Run "), delta("`abox repos add` "), sse("other", `{}`), delta("now.\n\n "), sse("answer", answered)}}
	h := serveStream(t, f)
	var pieces []string
	got, err := h.Answer(context.Background(), ask.Request{Question: "how?", Model: "acme/big#high"}, func(p string) { pieces = append(pieces, p) })
	if err != nil {
		t.Fatal(err)
	}
	if got != (ask.Answer{Text: "Run `abox repos add` now.", Model: "acme/big#high", CostUSD: 0.0123}) {
		t.Errorf("%+v", got)
	}
	if joined := strings.Join(pieces, ""); joined != "Run `abox repos add` now.\n\n " || pieces[0] != "Run " {
		t.Errorf("the pieces %q: leading spaces left out, the words as they came (a space ends the last; the answer is trimmed)", pieces)
	}
	if len(f.seen) != 1 || f.seen[0] != "POST /ask/stream text/event-stream" {
		t.Errorf("asked %q", f.seen)
	}
	f.events = []string{delta("t"), sse("answer", `{"model":"acme/big","costUSD":0.5,"unpriced":true}`)}
	if got, err := h.Answer(context.Background(), ask.Request{Question: "q", Model: "acme/big"}, nil); err != nil || got.CostUSD != 0 || !got.Unpriced || got.Text != "t" {
		t.Errorf("unpriced: %+v %v", got, err)
	}
}

// The box masks the stream however the harness cuts it: a value parted from its name, a token in two deltas, a PEM
// block, three KEY= lines; no piece ever holds the secret, and the pieces join into mask.Text of the whole.
func TestTheStreamIsMaskedHoweverItIsCut(t *testing.T) {
	token := "ghp_" + strings.Repeat("a1B2", 9)
	whole := "Use password: hunter22 here.\nThe token is " + token + " ok\n-----BEGIN " + "RSA PRIVATE KEY-----\nMIIEsecret\n" +
		"-----END RSA PRIVATE KEY-----\nA_ONE=v1\nA_TWO=v2\nA_THREE=v3\nend"
	var events []string
	for i := 0; i < len(whole); i += 5 {
		events = append(events, delta(whole[i:min(i+5, len(whole))]))
	}
	h := serveStream(t, &fakeStream{events: append(events, sse("answer", answered))})
	var pieces []string
	got, err := h.Answer(context.Background(), ask.Request{Question: "q", Model: "acme/big"}, func(p string) { pieces = append(pieces, p) })
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pieces {
		for _, secret := range []string{"hunter22", "a1B2a1B2", "MIIEsecret", "v1", "v2", "v3"} {
			if strings.Contains(p, secret) {
				t.Errorf("a piece holds %q: %q", secret, p)
			}
		}
	}
	if want := mask.Text(whole); strings.Join(pieces, "") != want || got.Text != strings.TrimSpace(want) {
		t.Errorf("pieces %q\n text %q\nwant %q", pieces, got.Text, want)
	}
	if len(pieces) < 4 {
		t.Errorf("%d pieces: the plain words came as they did", len(pieces))
	}
}

// Past 64 KiB the box cuts the answer at a character with the contract's note and closes the request: the harness ends
// the model's turn. Its cost is not known: unpriced.
func TestTheStreamIsCutAt64KiB(t *testing.T) {
	f := &fakeStream{more: func(w io.Writer) bool {
		_, err := io.WriteString(w, delta(strings.Repeat("é", 300)+" "))
		return err == nil
	}, closed: make(chan struct{})}
	h := serveStream(t, f)
	var sent int
	got, err := h.Answer(context.Background(), ask.Request{Question: "q", Model: "acme/big#high"}, func(p string) { sent += len(p) })
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Text) > ask.TextMax || sent > ask.TextMax || !strings.HasSuffix(got.Text, ask.CutNote) || !got.Unpriced || got.CostUSD != 0 ||
		got.Model != "acme/big#high" || !strings.HasSuffix(strings.TrimSuffix(got.Text, ask.CutNote), "é") {
		t.Errorf("cut: %d bytes (%d sent), unpriced %v, model %s, ends %q", len(got.Text), sent, got.Unpriced, got.Model, got.Text[len(got.Text)-40:])
	}
	select {
	case <-f.closed:
	case <-time.After(5 * time.Second):
		t.Error("the harness's request did not close at the cut")
	}
}

// The text the mask holds counts toward the cut: after one KEY= line (held for the dotenv rule) or a PEM block's BEGIN
// (held to its END), plain lines still end the answer at 64 KiB and close the request, where before the hold kept it
// open to the stream's 8 MiB.
func TestTheStreamIsCutAt64KiBWhileTheMaskHoldsText(t *testing.T) {
	for name, first := range map[string]string{
		"a KEY= line":         "Set it so:\n\nFOO=bar\n",
		"a PEM block's BEGIN": "The key:\n-----BEGIN " + "RSA PRIVATE KEY-----\n",
	} {
		t.Run(name, func(t *testing.T) {
			n := 0
			f := &fakeStream{events: []string{delta(first)}, more: func(w io.Writer) bool {
				n++
				_, err := io.WriteString(w, delta(fmt.Sprintf("line %d of plain text\n", n)))
				return err == nil && n < 400_000
			}, closed: make(chan struct{})}
			h := serveStream(t, f)
			var sent int
			got, err := h.Answer(context.Background(), ask.Request{Question: "q", Model: "acme/big"}, func(p string) { sent += len(p) })
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Text) > ask.TextMax || sent > ask.TextMax || !strings.HasSuffix(got.Text, ask.CutNote) || !got.Unpriced {
				t.Errorf("cut: %d bytes (%d sent), unpriced %v, ends %q", len(got.Text), sent, got.Unpriced, got.Text[max(0, len(got.Text)-60):])
			}
			select {
			case <-f.closed:
				// The handler closes f.closed after its last write of n: read n only then (the race detector).
				if n*len("line 9999 of plain text\n") > 4*ask.TextMax {
					t.Errorf("%d deltas were read: the cut did not close the request", n)
				}
			case <-time.After(5 * time.Second):
				t.Error("the harness's request did not close at the cut")
			}
		})
	}
}

// The cut is at a character: two-byte characters past an odd byte are cut whole, never one byte of one.
func TestTheCutIsAtACharacter(t *testing.T) {
	for _, lead := range []string{"", "a"} {
		var sent strings.Builder
		p := &ask.Pieces{Emit: func(piece string) { sent.WriteString(piece) }}
		p.Add(lead)
		for i := 0; i < 100 && p.Add(strings.Repeat("é", 1000)); i++ {
		}
		p.End()
		got := p.Text()
		if !utf8.ValidString(got) || sent.String() != got || !strings.HasSuffix(got, "é"+ask.CutNote) || len(got) > ask.TextMax {
			t.Errorf("lead %q: %d bytes, valid %v, ends %q", lead, len(got), utf8.ValidString(got), got[max(0, len(got)-40):])
		}
	}
}

// End after a cut gives nothing: the text the mask still held (a word not ended) stays out, the note last.
func TestEndAfterACutGivesNothing(t *testing.T) {
	var sent strings.Builder
	p := &ask.Pieces{Emit: func(piece string) { sent.WriteString(piece) }}
	// the words pass the limit (the note's room) while the bytes taken stay under TextMax, a last word held
	if p.Add(strings.Repeat("word ", 13104) + "\ntail") {
		t.Fatal("not cut")
	}
	p.End()
	if got := p.Text(); !strings.HasSuffix(got, ask.CutNote) || strings.Contains(got, "tail") || sent.String() != got {
		t.Errorf("%d bytes, ends %q", len(got), got[max(0, len(got)-40):])
	}
}

// A harness built for revision 1 answers ask_stream 404: the box asks POST /ask, and its text goes through the same
// mask (one piece or a few).
func TestAHarnessWithoutTheStreamIsAskedTheWholeAnswer(t *testing.T) {
	f := &fakeStream{status: 404, body: `{"error":"POST /ask/stream is not an operation of agent-harness@1","kind":"rejected"}`,
		ask: `{"text":"Set password: hunter22 and go","model":"acme/big","costUSD":0.25,"unpriced":false}`}
	h := serveStream(t, f)
	if _, err := h.AskStream(context.Background(), ask.Request{Question: "q", Model: "acme/big"}, &ask.Pieces{}); !errors.Is(err, ask.ErrNoStream) {
		t.Fatalf("AskStream: %v, want ErrNoStream", err)
	}
	var pieces []string
	got, err := h.Answer(context.Background(), ask.Request{Question: "q", Model: "acme/big"}, func(p string) { pieces = append(pieces, p) })
	if err != nil {
		t.Fatal(err)
	}
	if got != (ask.Answer{Text: "Set password: [MASKED] and go", Model: "acme/big", CostUSD: 0.25}) || strings.Join(pieces, "") != got.Text {
		t.Errorf("%+v, pieces %q", got, pieces)
	}
	if want := []string{"POST /ask/stream text/event-stream", "POST /ask/stream text/event-stream", "POST /ask application/json"}; strings.Join(f.seen, "|") != strings.Join(want, "|") {
		t.Errorf("asked %q", f.seen)
	}
	// a harness that answers 405 (the path known, not its method) is asked POST /ask too
	f.seen, f.status = nil, http.StatusMethodNotAllowed
	if got, err := h.Answer(context.Background(), ask.Request{Question: "q", Model: "acme/big"}, nil); err != nil || got.Text != "Set password: [MASKED] and go" {
		t.Errorf("405: %+v %v", got, err)
	}
	if len(f.seen) != 2 || f.seen[1] != "POST /ask application/json" {
		t.Errorf("405: asked %q", f.seen)
	}
	// a harness whose manifest names revision 1 is never asked the stream
	f.seen = nil
	h.Revision = 1
	if got, err := h.Answer(context.Background(), ask.Request{Question: "q", Model: "acme/big"}, nil); err != nil || got.Text != "Set password: [MASKED] and go" {
		t.Errorf("revision 1: %+v %v", got, err)
	}
	if len(f.seen) != 1 || f.seen[0] != "POST /ask application/json" {
		t.Errorf("revision 1: asked %q", f.seen)
	}
}

// A refusal before the stream is ask's (its status and kind); an error event is the model's failure or a refusal by its
// kind; a stream that ends without its answer, or that is not a stream, says so.
func TestTheStreamsFailuresAreAsks(t *testing.T) {
	for _, c := range []struct {
		name string
		f    *fakeStream
		want string
		is   string
	}{
		{"a model it cannot run", &fakeStream{status: 422, body: `{"error":"no such model","kind":"model_unusable"}`},
			"the model acme/big cannot answer: no such model. Run sudo abox model set abox REF to choose another", "refused"},
		{"busy", &fakeStream{status: 503, body: `{"error":"another question is being answered","kind":"unavailable"}`}, "another question is being answered", "refused"},
		{"the model failed midway", &fakeStream{events: []string{delta("Half "), sse("error", `{"error":"the model did not answer: overloaded","kind":"failed"}`)}},
			"the model did not answer: overloaded", "failed"},
		{"refused midway", &fakeStream{events: []string{sse("error", `{"error":"signed out","kind":"rejected","hint":"sign in"}`)}}, "signed out (sign in)", "refused"},
		{"an error it does not say", &fakeStream{events: []string{sse("error", `{}`)}}, "the harness h's stream ended with an error it did not say", ""},
		{"no answer event", &fakeStream{events: []string{delta("Half ")}}, "the harness h's answer was cut short", ""},
		{"a delta of another form", &fakeStream{events: []string{sse("delta", `[1]`)}}, "the harness h's delta does not have the expected form", ""},
		{"no model", &fakeStream{events: []string{delta("t"), sse("answer", `{"model":"","costUSD":0}`)}}, "does not name the model that answered", ""},
		{"a negative cost", &fakeStream{events: []string{delta("t"), sse("answer", `{"model":"acme/big","costUSD":-1}`)}}, "has no valid cost", ""},
		{"only spaces", &fakeStream{events: []string{delta("   "), sse("answer", answered)}}, "the model gave an empty answer: ask again", "failed"},
		{"a line too long", &fakeStream{events: []string{delta(strings.Repeat("x", 1<<20))}}, "has a line longer than 1048576 bytes", ""},
	} {
		h := serveStream(t, c.f)
		_, err := h.Answer(context.Background(), ask.Request{Question: "q", Model: "acme/big"}, nil)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		var refusal *ask.Refusal
		var failure *ask.Failure
		if got := map[bool]string{true: "refused"}[errors.As(err, &refusal)] + map[bool]string{true: "failed"}[errors.As(err, &failure)]; got != c.is {
			t.Errorf("%s: %q is %q, want %q", c.name, err, got, c.is)
		}
	}
}

// A cancel (Ctrl-C) while the stream comes is a cancel, never a cut answer; the harness sees its request close.
func TestACancelWhileTheStreamComesIsACancel(t *testing.T) {
	f := &fakeStream{events: []string{delta("Run ")}, more: func(io.Writer) bool { time.Sleep(20 * time.Millisecond); return true },
		closed: make(chan struct{})}
	h := serveStream(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan struct{})
	_, err := h.Answer(ctx, ask.Request{Question: "q", Model: "acme/big"}, func(string) {
		select {
		case <-got:
		default:
			close(got)
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("a cancel while the stream comes: %v", err)
	}
	select {
	case <-f.closed:
	case <-time.After(5 * time.Second):
		t.Error("the harness's request did not close")
	}
}
