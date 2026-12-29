package askcmd

import (
	"errors"
	"strings"
	"testing"
)

// read gives the lines to an eventLines in pieces of n bytes, the last line maybe without its end.
func read(text string, n int) (*eventLines, []string) {
	var pieces []string
	l := &eventLines{piece: func(p string) { pieces = append(pieces, p) }}
	for rest := text; rest != ""; {
		k := min(n, len(rest))
		_, _ = l.Write([]byte(rest[:k]))
		rest = rest[k:]
	}
	l.flush()
	return l, pieces
}

// `abox admin op abox.ask_stream`'s lines, however ssh cuts them: each piece in turn, the beats skipped, the answer
// from its event, the final line last.
func TestTheStreamsLinesGiveThePiecesAndTheAnswer(t *testing.T) {
	text := `{"id":"","event":{"delta":"Run "}}` + "\n" + `{"id":"","beat":true}` + "\n" + `{"id":"","event":{"delta":"abox \"repos\"\n"}}` + "\n" +
		`{"id":"","event":{"answer":{"text":"Run abox \"repos\"","model":"acme/big","costUSD":0.5,"unpriced":false,"masked":1}}}` + "\n" +
		`{"id":"","ok":true,"result":{"end":"done"}}`
	for _, n := range []int{1, 3, 7, 64, len(text)} {
		l, pieces := read(text, n)
		got, err := l.result(nil)
		if err != nil || strings.Join(pieces, "|") != "Run |abox \"repos\"\n" || got.Text != `Run abox "repos"` || got.Model != "acme/big" || got.CostUSD != 0.5 || got.Masked != 1 {
			t.Errorf("pieces of %d: %+v %v %q", n, got, err, pieces)
		}
	}
}

// The operation's refusal is its words; lines of another form, or none, are the transport's error, else the release's.
func TestTheStreamsLinesSayWhatWentWrong(t *testing.T) {
	transport := errors.New("ssh: the box did not answer")
	for _, c := range []struct {
		name, text string
		err        error
		want       string
	}{
		{"refused", `{"id":"","ok":false,"error":{"kind":"refused","detail":"no model is set for abox ask."}}` + "\n", transport, "no model is set for abox ask."},
		{"failed midway", `{"id":"","event":{"delta":"Half "}}` + "\n" + `{"id":"","ok":false,"error":{"kind":"failed","detail":"overloaded"}}` + "\n", nil, "overloaded"},
		{"nothing", "", transport, transport.Error()},
		{"nothing, no error", "", nil, "the box's answer is not what this client expects"},
		{"a line of another form", "sudo: a password is required\n", transport, transport.Error()},
		{"a line after the final one", `{"id":"","ok":true,"result":{"end":"done"}}` + "\n" + `{"id":"","beat":true}` + "\n", nil, "not what this client expects"},
		{"done without the answer", `{"id":"","ok":true,"result":{"end":"done"}}` + "\n", nil, "not what this client expects"},
		{"a line too long", strings.Repeat("x", eventLineMax+1), nil, "not what this client expects"},
	} {
		l, _ := read(c.text, 4096)
		got, err := l.result(c.err)
		if got != nil || err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}
}
