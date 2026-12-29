package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/ask"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/mask"
)

// streamHarness answers POST /ask/stream with its events, flushed one by one (a harness of revision 2); after them it
// holds the request until its caller closes it when hold is set, and says so.
type streamHarness struct {
	events []string
	hold   bool
	asked  []ask.Request
	sent   chan struct{}
	closed chan struct{}
}

func (f *streamHarness) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/ask/stream" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	data, _ := io.ReadAll(r.Body)
	var req ask.Request
	_ = json.Unmarshal(data, &req)
	f.asked = append(f.asked, req)
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	for _, e := range f.events {
		_, _ = io.WriteString(w, e)
		w.(http.Flusher).Flush()
	}
	if f.hold {
		f.sent <- struct{}{}
		<-r.Context().Done()
		f.closed <- struct{}{}
	}
}

// serveAs: the harness's socket answered by h (askDial reaches it).
func serveAs(t *testing.T, h http.Handler) {
	t.Helper()
	sock := filepath.Join(contracttest.ShortDir(t), "h.sock")
	contracttest.Serve(t, sock, h)
	prev := askDial
	askDial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, sock)
	}
	t.Cleanup(func() { askDial = prev })
}

func streamEvent(name, data string) string { return "event: " + name + "\ndata: " + data + "\n\n" }

func streamDelta(text string) string { return streamEvent("delta", fmt.Sprintf(`{"text":%q}`, text)) }

// askStream runs abox.ask_stream as `abox admin op` does: its event lines, then its final answer.
func (w *credWorld) askStream(ctx context.Context, args string, out io.Writer) Answer {
	w.t.Helper()
	line := `{"v":1,"id":"0123456789abcdef","op":"abox.ask_stream","args":` + args +
		`,"actor":{"session":"0123abcd","login_at":"` + w.d.Actor.LoginAt.Format(time.RFC3339) + `"}}`
	req, o, login, err := ParseRequest([]byte(line), Lookup)
	if err != nil {
		w.t.Fatal(err)
	}
	return HandleStream(ctx, WebDeps(w.d, req, login), o, req, out)
}

// askWhole runs abox.ask_stream to its end: the answer, Result the *AskAnswer of its last event, and every line written.
func (w *credWorld) askWhole(args string) (Answer, string) {
	w.t.Helper()
	var out bytes.Buffer
	a := w.askStream(context.Background(), args, &out)
	if a.OK {
		events := streamEvents(w.t, strings.Split(strings.TrimSpace(out.String()), "\n"))
		a.Result = events[len(events)-1].Answer
	}
	return a, out.String() + string(a.Line())
}

// streamEvents: the events of the lines written, beats left out.
func streamEvents(t *testing.T, got []string) []AskEvent {
	t.Helper()
	var out []AskEvent
	for _, line := range got {
		var l struct {
			ID    string    `json:"id"`
			Event *AskEvent `json:"event"`
			Beat  bool      `json:"beat"`
		}
		if err := json.Unmarshal([]byte(line), &l); err != nil || l.ID != goodID {
			t.Fatalf("a line of another form: %q", line)
		}
		if !l.Beat {
			out = append(out, *l.Event)
		}
	}
	return out
}

// abox.ask_stream: a root read, a stream, never an extension page's.
func TestAboxAskStreamIsABodyStream(t *testing.T) {
	t.Parallel()
	op := Must("abox.ask_stream")
	// the web asks it too: by a POST whose body is its arguments, never a GET's query
	if op.Stream == nil || op.Run != nil || !op.Root || op.Write || !op.NoPage || op.CLIOnly || !op.Body || op.Timeout != AskTimeout {
		t.Errorf("%+v", op)
	}

}

// The answer comes as the harness writes it, masked by the box however it is cut: the deltas in order, then the answer
// whole; the question reaches the harness with the abox agent's model; the audit line is abox.ask's under its own name.
func TestAboxAskStreamSendsTheAnswerAsItComes(t *testing.T) {
	w := askWorld(t, &askHarness{status: 200, body: answered}, `{"default": "acme/big", "abox": "acme/small#low"}`)
	f := &streamHarness{events: []string{streamDelta("Run **abox "), streamDelta("repos add** with pass"), streamDelta("word: hunter22 "),
		streamDelta("then go.\n\nDone."), streamEvent("answer", `{"model":"acme/small#low","costUSD":0.0123,"unpriced":false}`)}}
	serveAs(t, f)
	out := newLines()
	a := w.askStream(context.Background(), `{"question":"`+askQuestion+`"}`, out)
	if !a.OK || fmt.Sprint(a.Result) != "{done}" {
		t.Fatalf("the final answer: %s", a.Line())
	}
	events := streamEvents(t, out.all())
	if len(events) < 3 {
		t.Fatalf("%d events: the words came as they did", len(events))
	}
	var joined strings.Builder
	for _, e := range events[:len(events)-1] {
		if e.Answer != nil || e.Delta == "" {
			t.Fatalf("a delta of another form: %+v", e)
		}
		joined.WriteString(e.Delta)
	}
	want := mask.Text("Run **abox repos add** with password: hunter22 then go.\n\nDone.")
	if events[0].Delta != "Run **abox " || joined.String() != want || strings.Contains(want, "hunter22") {
		t.Errorf("the deltas %+v", events)
	}
	last := events[len(events)-1]
	if last.Answer == nil || !reflect.DeepEqual(*last.Answer, AskAnswer{Answer: ask.Answer{Text: want, Model: "acme/small#low", CostUSD: 0.0123}}) {
		t.Errorf("the answer %+v", last.Answer)
	}
	if len(f.asked) != 1 || f.asked[0].Question != askQuestion || f.asked[0].Model != "acme/small#low" || f.asked[0].Context == "" {
		t.Errorf("asked %+v", f.asked)
	}
	entries := w.audit()
	if len(entries) != 1 || entries[0].Op != "abox.ask_stream" || entries[0].Outcome != "ok" || entries[0].Args["cost_usd"] != 0.0123 {
		t.Fatalf("%+v", entries)
	}
	for _, line := range out.all() {
		if strings.Contains(line, "hunter22") {
			t.Errorf("a line holds the value: %s", line)
		}
	}
	w.swept(string(a.Line()))
}

// A harness built for revision 1 has no ask_stream: the box asks it POST /ask only (never the stream, which its server
// may answer before it reads the body, and close), and sends its text through the same mask: a delta, then the answer.
// One that names revision 2 and answers 404 is asked POST /ask after it.
func TestAboxAskStreamFallsBackToTheWholeAnswer(t *testing.T) {
	const whole = `{"text":"Set password: hunter22 and go.","model":"acme/big","costUSD":0.25,"unpriced":false}`
	want := mask.Text("Set password: hunter22 and go.")
	for _, revision := range []int{1, 2} {
		f := &askHarness{status: 200, body: whole}
		w := askWorld(t, f, `{"default": "acme/big"}`)
		seen := &pathsSeen{next: f}
		serveAs(t, seen)
		if revision == 1 {
			instance := filepath.Join(w.root, "etc", "abox", "instance.json")
			data, err := os.ReadFile(instance)
			if err != nil || !strings.Contains(string(data), `,"revision":2`) {
				t.Fatalf("the installed manifest names no revision 2: %v", err)
			}
			if err := os.WriteFile(instance, []byte(strings.ReplaceAll(string(data), `,"revision":2`, "")), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		out := newLines()
		if a := w.askStream(context.Background(), `{"question":"q"}`, out); !a.OK {
			t.Fatalf("revision %d: %s", revision, a.Line())
		}
		events := streamEvents(t, out.all())
		if strings.Contains(want, "hunter22") || len(events) != 2 || events[0].Delta != want || events[1].Answer == nil ||
			events[1].Answer.Text != want || events[1].Answer.CostUSD != 0.25 {
			t.Errorf("revision %d: %+v", revision, events)
		}
		asked := map[int]string{1: "POST /ask", 2: "POST /ask/stream|POST /ask"}[revision]
		if got := strings.Join(seen.paths, "|"); got != asked || len(f.asked) != 1 {
			t.Errorf("revision %d: asked %q (%d answered), want %q", revision, got, len(f.asked), asked)
		}
	}
}

// pathsSeen keeps the paths asked and reads each body (a server that reads the request before it answers 404), then
// hands the request to next.
type pathsSeen struct {
	next  http.Handler
	paths []string
}

func (p *pathsSeen) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.paths = append(p.paths, r.Method+" "+r.URL.Path)
	data, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(strings.NewReader(string(data)))
	p.next.ServeHTTP(w, r)
}

// A refusal is abox.ask's (its kind, its words, its audit line under the stream's name); no event is sent.
func TestAboxAskStreamRefusals(t *testing.T) {
	w := askWorld(t, &askHarness{status: 200, body: answered}, `{}`)
	out := newLines()
	a := w.askStream(context.Background(), `{"question":"q"}`, out)
	if a.OK || a.Error.Kind != KindRefused || !strings.Contains(a.Error.Detail, "no model is set for abox ask") || len(out.all()) != 0 {
		t.Errorf("%s, %q", a.Line(), out.all())
	}
	if a := w.askStream(context.Background(), `{"question":" "}`, out); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("an empty question: %s", a.Line())
	}
	entries := w.audit()
	if len(entries) != 2 || entries[0].Op != "abox.ask_stream" || entries[0].Outcome != "refused" {
		t.Errorf("%+v", entries)
	}
	// the model failing midway is a failure, its words the harness's
	f := &streamHarness{events: []string{streamDelta("Half "), streamEvent("error", `{"error":"the model did not answer: overloaded","kind":"failed"}`)}}
	w = askWorld(t, &askHarness{status: 200, body: answered}, `{"default": "acme/big"}`)
	serveAs(t, f)
	if a := w.askStream(context.Background(), `{"question":"q"}`, newLines()); a.OK || a.Error.Kind != KindFailed || !strings.Contains(a.Error.Detail, "overloaded") {
		t.Errorf("failed midway: %s", a.Line())
	}
}

// Its peer's going (a Ctrl-C ends `abox admin op`, whose output then fails) ends the question: the harness's request
// closes (it ends the model's turn) and the audit line says cancelled.
func TestAboxAskStreamEndsWhenItsPeerGoes(t *testing.T) {
	w := askWorld(t, &askHarness{status: 200, body: answered}, `{"default": "acme/big"}`)
	f := &streamHarness{events: []string{streamDelta("Run ")}, hold: true, sent: make(chan struct{}, 1), closed: make(chan struct{}, 1)}
	serveAs(t, f)
	shortBeat(t, 20*time.Millisecond)
	out := newLines()
	done := make(chan Answer, 1)
	go func() { done <- w.askStream(context.Background(), `{"question":"q"}`, out) }()
	select {
	case <-f.sent:
	case <-time.After(30 * time.Second):
		t.Fatal("the harness was not asked")
	}
	for deadline := time.Now().Add(30 * time.Second); !strings.Contains(strings.Join(out.all(), ""), `"delta":"Run "`); {
		if time.Now().After(deadline) {
			t.Fatalf("no delta: %q", out.all())
		}
		time.Sleep(10 * time.Millisecond)
	}
	out.fail()
	select {
	case <-f.closed:
	case <-time.After(30 * time.Second):
		t.Fatal("the harness's request stayed open")
	}
	select {
	case a := <-done:
		if a.OK {
			t.Errorf("%s", a.Line())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the stream did not end")
	}
	if entries := w.audit(); len(entries) != 1 || entries[0].Op != "abox.ask_stream" || entries[0].Outcome != "cancelled" {
		t.Errorf("%+v", entries)
	}
}
