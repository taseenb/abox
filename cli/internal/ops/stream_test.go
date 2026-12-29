package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/sys/systest"
	"github.com/taseenb/abox/cli/internal/testkey"
)

func TestAStreamIsARead(t *testing.T) {
	t.Parallel()
	stream := func(context.Context, Deps, any, func(any) error) error { return nil }
	run := func(context.Context, Deps, any) (any, error) { return nil, nil }
	base := func() *Op {
		return &Op{Name: "x.follow", Root: true, Timeout: StreamTimeout, Decode: strict[NoArgs], Stream: stream}
	}
	if err := checkOp(base()); err != nil {
		t.Fatalf("a plain stream refused: %v", err)
	}
	if body := base(); func() error { body.Body = true; return checkOp(body) }() != nil {
		t.Fatal("a stream asked with a body refused")
	}
	for name, change := range map[string]func(*Op){
		"a write":           func(o *Op) { o.Write = true },
		"sensitive":         func(o *Op) { o.Sensitive = true },
		"a plan":            func(o *Op) { o.Plan = true },
		"a callback":        func(o *Op) { o.Callback = true },
		"a cache":           func(o *Op) { o.CacheFor = time.Minute },
		"an answer size":    func(o *Op) { o.AnswerMax = 1 << 24 },
		"Run and Stream":    func(o *Op) { o.Run = run },
		"neither":           func(o *Op) { o.Stream = nil },
		"no timeout":        func(o *Op) { o.Timeout = 0 },
		"past its 25 min":   func(o *Op) { o.Timeout = StreamTimeout + time.Second },
		"a body, no stream": func(o *Op) { o.Stream, o.Run, o.Body = nil, run, true },
	} {
		op := base()
		change(op)
		if err := checkOp(op); err == nil {
			t.Errorf("%s: registered", name)
		}
	}
	follow := Must("journal.follow")
	if follow.Stream == nil || follow.Run != nil || follow.Write || follow.Timeout != 25*time.Minute {
		t.Errorf("journal.follow: %+v", follow)
	}
	// a stream has no single answer: Do and Handle refuse it
	d, _ := world(t)
	if _, err := Do(context.Background(), d, follow, JournalFollowArgs{}); KindOf(err) != KindBadRequest {
		t.Errorf("Do of a stream: %v", err)
	}
	if a := Handle(context.Background(), webDeps(d), follow, Request{ID: goodID, Args: json.RawMessage(`{}`)}); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("Handle of a stream: %+v", a)
	}
}

func webDeps(d Deps) Deps {
	d.Actor = Actor{Via: ViaWeb, Session: "89abcdef", LoginAt: now.Add(-time.Minute)}
	d.Request = goodID
	return d
}

// lines keeps the lines written and fails every write once failing is set (the peer gone).
type lines struct {
	mu      sync.Mutex
	got     []string
	failing bool
	wrote   chan struct{}
}

func newLines() *lines { return &lines{wrote: make(chan struct{}, 64)} }

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failing {
		return 0, errors.New("write: broken pipe")
	}
	for _, line := range strings.SplitAfter(string(p), "\n") {
		if line != "" {
			l.got = append(l.got, line)
		}
	}
	select {
	case l.wrote <- struct{}{}:
	default:
	}
	return len(p), nil
}

func (l *lines) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.got...)
}

func (l *lines) fail() {
	l.mu.Lock()
	l.failing = true
	l.mu.Unlock()
}

func shortBeat(t *testing.T, d time.Duration) {
	t.Helper()
	was := streamBeat
	streamBeat = d
	t.Cleanup(func() { streamBeat = was })
}

func TestAStreamBeats(t *testing.T) {
	shortBeat(t, 30*time.Millisecond)
	d, _ := world(t)
	d = webDeps(d)
	req := Request{ID: goodID, Args: json.RawMessage(`{}`)}
	op := &Op{Name: "x.follow", Timeout: time.Minute, Decode: strict[NoArgs],
		Stream: func(ctx context.Context, _ Deps, _ any, emit func(any) error) error {
			if err := emit("one"); err != nil {
				return err
			}
			time.Sleep(100 * time.Millisecond)
			return emit(map[string]bool{"gap": true})
		}}
	out := newLines()
	a := HandleStream(context.Background(), d, op, req, out)
	if !a.OK || fmt.Sprint(a.Result) != "{done}" {
		t.Fatalf("the final answer: %+v", a)
	}
	got := out.all()
	// a beat may land before or after either event under load: the events keep their order, the beats come between
	beats, events := 0, []string{}
	for _, line := range got {
		if line == `{"id":"0123456789abcdef","beat":true}`+"\n" {
			beats++
		} else {
			events = append(events, line)
		}
	}
	want := []string{`{"id":"0123456789abcdef","event":"one"}` + "\n", `{"id":"0123456789abcdef","event":{"gap":true}}` + "\n"}
	if fmt.Sprint(events) != fmt.Sprint(want) || beats < 2 {
		t.Errorf("lines %q", got)
	}
	if line := string(a.Line()); line != `{"id":"0123456789abcdef","ok":true,"result":{"end":"done"}}` {
		t.Errorf("the final line %s", line)
	}
	waits := func(ctx context.Context, _ Deps, _ any, _ func(any) error) error { <-ctx.Done(); return ctx.Err() }
	op = &Op{Name: "x.follow", Timeout: 50 * time.Millisecond, Decode: strict[NoArgs], Stream: waits}
	if a := HandleStream(context.Background(), d, op, req, newLines()); string(a.Line()) != `{"id":"0123456789abcdef","ok":true,"result":{"end":"timeout"}}` {
		t.Errorf("past its timeout: %s", a.Line())
	}
	op = &Op{Name: "x.follow", Timeout: time.Minute, Decode: strict[NoArgs],
		Stream: func(context.Context, Deps, any, func(any) error) error { return Refused("no such thing") }}
	if a := HandleStream(context.Background(), d, op, req, newLines()); a.OK || a.Error.Kind != KindRefused {
		t.Errorf("a failure: %+v", a)
	}
	out = newLines()
	out.fail()
	op = &Op{Name: "x.follow", Timeout: time.Minute, Decode: strict[NoArgs], Stream: waits}
	done := make(chan Answer, 1)
	go func() { done <- HandleStream(context.Background(), d, op, req, out) }()
	select {
	case a := <-done:
		if a.OK {
			t.Errorf("a stream whose peer went: %+v", a)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a stream whose beat could not be written did not end")
	}
	if a := HandleStream(context.Background(), d, op, Request{ID: goodID, Args: json.RawMessage(`{"` + marker + `":1}`)}, newLines()); a.OK || a.Error.Kind != KindBadRequest || strings.Contains(string(a.Line()), marker) {
		t.Errorf("bad arguments: %s", a.Line())
	}
}

// journal.follow's runner waits for the context (journalctl -f runs until it ends), so an event that cannot be written
// must end it itself, and a stream that then returns no error still answers that its peer went, never "done".
func TestAnEventThatCannotBeWrittenEndsTheStream(t *testing.T) {
	shortBeat(t, time.Hour) // no beat: only the event's failure can end it
	d, _ := world(t)
	d = webDeps(d)
	out := newLines()
	op := &Op{Name: "x.follow", Timeout: time.Minute, Decode: strict[NoArgs],
		Stream: func(ctx context.Context, _ Deps, _ any, emit func(any) error) error {
			out.fail()
			_ = emit("one") // as a runner's copy of journalctl's output: the error stays there
			<-ctx.Done()
			return nil
		}}
	done := make(chan Answer, 1)
	go func() {
		done <- HandleStream(context.Background(), d, op, Request{ID: goodID, Args: json.RawMessage(`{}`)}, out)
	}()
	select {
	case a := <-done:
		if a.OK || !strings.Contains(string(a.Line()), "its peer went") {
			t.Errorf("a stream whose event could not be written: %s", a.Line())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a stream whose event could not be written did not end")
	}
}

// Events closer together than a beat's time put the beat off (a timer never reset beat between them).
func TestEventsPutTheBeatOff(t *testing.T) {
	shortBeat(t, 150*time.Millisecond)
	d, _ := world(t)
	d = webDeps(d)
	op := &Op{Name: "x.follow", Timeout: time.Minute, Decode: strict[NoArgs],
		Stream: func(ctx context.Context, _ Deps, _ any, emit func(any) error) error {
			for i := 0; i < 45; i++ {
				if err := emit(i); err != nil {
					return err
				}
				time.Sleep(10 * time.Millisecond)
			}
			return nil
		}}
	out := newLines()
	if a := HandleStream(context.Background(), d, op, Request{ID: goodID, Args: json.RawMessage(`{}`)}, out); !a.OK {
		t.Fatalf("the final answer: %s", a.Line())
	}
	for _, line := range out.all() {
		if strings.Contains(line, `"beat":true`) {
			t.Fatalf("a beat between events 10 ms apart, with a beat every 150 ms: %q", out.all())
		}
	}
}

func TestAStreamRefusesALoginInTheFuture(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	d = webDeps(d)
	d.Actor.LoginAt = now.Add(time.Hour)
	started := false
	op := &Op{Name: "x.follow", Timeout: time.Minute, Decode: strict[NoArgs],
		Stream: func(context.Context, Deps, any, func(any) error) error { started = true; return nil }}
	a := HandleStream(context.Background(), d, op, Request{ID: goodID, Args: json.RawMessage(`{}`)}, newLines())
	if a.OK || a.Error.Kind != KindBadRequest || started {
		t.Errorf("a login in the future: %s (started %v)", a.Line(), started)
	}
}

var (
	ghToken = testkey.Of("classic", "0123456789abcdefghijABCDEFGHIJ012345")
	bearer  = strings.Join([]string{"eyJhbGciOiJIUzI1NiJ9", "eyJzdWIiOiJhYm94In0", "c2lnbmF0dXJlLXZhbHVl"}, ".")
)

func journalLine(seq int, msg string) string {
	e := map[string]any{
		"__CURSOR":             fmt.Sprintf("s=632d28cecf54408c843f9b7e92642589;i=%x", seq),
		"__REALTIME_TIMESTAMP": fmt.Sprint(1794995903454958 + seq),
		"_SYSTEMD_UNIT":        "abox-agentd.service", "SYSLOG_IDENTIFIER": "agentd-wrapper", "_PID": "42", "PRIORITY": "6",
		"MESSAGE": msg,
	}
	b, _ := json.Marshal(e)
	return string(b) + "\n"
}

func TestTheJournalLeavesTheHelperMasked(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	d = webDeps(d)
	r := d.S.Runner.(*systest.FakeRunner)
	secrets := journalLine(1, `{"level":"info","token":"`+ghToken+`"}`) +
		journalLine(2, "Authorization: Bearer "+bearer) +
		journalLine(3, "cloning https://x-access-token:"+ghToken+"@github.com/o/r.git") +
		journalLine(4, "nothing secret here")
	r.On("journalctl").Prints(secrets)
	a := Handle(context.Background(), d, Must("journal.read"), Request{ID: goodID, Args: json.RawMessage(`{"units":["agentd"],"lines":4}`)})
	if !a.OK {
		t.Fatalf("%+v", a.Error)
	}
	read := a.Result.(JournalRead)
	if len(read.Entries) != 4 || read.Cursor != "s=632d28cecf54408c843f9b7e92642589;i=4" || read.Entries[3].Message != "nothing secret here" {
		t.Fatalf("%+v", read)
	}
	line := string(a.Line())
	if strings.Contains(line, ghToken) || strings.Contains(line, bearer) || strings.Count(line, "[MASKED]") < 3 {
		t.Errorf("the snapshot is not masked: %s", line)
	}
	if calls := r.Calls(); len(calls) != 1 || !strings.HasSuffix(calls[0], " -u abox-agentd.service -n 4") {
		t.Errorf("calls %q", calls)
	}
	r = &systest.FakeRunner{}
	r.On("journalctl").Once().Prints(secrets)
	r.On("journalctl").Once().Prints(journalLine(5, "password="+ghToken))
	d.S.Runner = r
	out := newLines()
	a = HandleStream(context.Background(), d, Must("journal.follow"), Request{ID: goodID,
		Args: json.RawMessage(`{"after":"s=632d28cecf54408c843f9b7e92642589;i=0"}`)}, out)
	if !a.OK {
		t.Fatalf("%+v", a.Error)
	}
	events := strings.Join(out.all(), "")
	if strings.Count(events, `"event":{"entry":{`) != 5 || strings.Contains(events, ghToken) || strings.Contains(events, bearer) {
		t.Errorf("the stream is not masked:\n%s", events)
	}
}

func TestTheJournalsArguments(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	d = webDeps(d)
	if err := os.WriteFile(d.P.ConfigDeployed, []byte(`{"extensions": {"opencode": {}}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{`{"lines":501}`, `{"lines":-1}`, `{"units":["` + marker + `"]}`, `{"units":["web","sshd"]}`, `{"after":"x"}`} {
		a := Handle(context.Background(), d, Must("journal.read"), Request{ID: goodID, Args: json.RawMessage(args)})
		if a.OK || a.Error.Kind != KindBadRequest || strings.Contains(string(a.Line()), marker) {
			t.Errorf("%s: %s", args, a.Line())
		}
	}
	r := d.S.Runner.(*systest.FakeRunner)
	r.On("journalctl").Prints("")
	a := Handle(context.Background(), d, Must("journal.read"), Request{ID: goodID, Args: json.RawMessage(`{}`)})
	if !a.OK || a.Result.(JournalRead).Entries == nil || a.Result.(JournalRead).Cursor != "" {
		t.Errorf("an empty journal: %s", a.Line())
	}
	if calls := r.Calls(); len(calls) != 1 || !strings.HasSuffix(calls[0], " -u abox-opencode.service -u abox-agentd.service -u abox-web.service -n 100") {
		t.Errorf("the default: %q", calls)
	}
	a = Handle(context.Background(), d, Must("journal.read"), Request{ID: goodID,
		Args: json.RawMessage(`{"units":["helper","agentd","harness","web","secrets-proxy"],"lines":3}`)})
	if !a.OK {
		t.Fatalf("the five units: %s", a.Line())
	}
	if calls := r.Calls(); len(calls) != 2 || !strings.HasSuffix(calls[1],
		" -u abox-opencode.service -u abox-agentd.service -u abox-web.service -u abox-secrets-proxy.* -u abox-admin@*.service -n 3") {
		t.Errorf("the five: %q", calls)
	}
	for _, after := range []string{`"zz"`, `"s=00"`} {
		r := &systest.FakeRunner{}
		r.On("journalctl").Exits(1).Complains("Failed to seek to cursor: Invalid argument\n")
		d.S.Runner = r
		a := HandleStream(context.Background(), d, Must("journal.follow"), Request{ID: goodID, Args: json.RawMessage(`{"after":` + after + `}`)}, newLines())
		if a.OK || a.Error.Kind != KindBadCursor || strings.Contains(string(a.Line()), "zz") {
			t.Errorf("%s: %s", after, a.Line())
		}
	}
}

// The journal's longest answers, JSON-escaped, fit the web server's limits.
func TestTheJournalsLongestAnswersFitTheWebsLimits(t *testing.T) {
	t.Parallel()
	ts, err := os.ReadFile(filepath.Join("..", "..", "..", "runner", "src", "web", "admin.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ANSWER_MAX_BYTES = 1024 * 1024;", "STREAM_LINE_MAX_BYTES = 1024 * 1024;"} {
		if !strings.Contains(string(ts), want) {
			t.Fatalf("admin.ts lost %q", want)
		}
	}
	const answerDefault, streamLine = 1 << 20, 1 << 20
	limit := Must("journal.read").AnswerMax
	if limit == 0 {
		limit = answerDefault
	}
	for _, worst := range []string{"<", `"`, `\`, "&"} {
		entry := func(seq int) string {
			e := map[string]any{
				"__CURSOR":          fmt.Sprintf("s=632d28cecf54408c843f9b7e92642589;i=%x;b=%s", seq, strings.Repeat("0", 400)),
				"_SYSTEMD_UNIT":     "abox-agentd.service",
				"SYSLOG_IDENTIFIER": strings.Repeat(worst, 4096), "MESSAGE": strings.Repeat(worst, 8<<10),
			}
			b, _ := json.Marshal(e)
			return string(b) + "\n"
		}
		d, _ := world(t)
		d = webDeps(d)
		if !raceDetector { // 500 entries of about 12 KB: read by the run without the race detector
			var all strings.Builder
			for seq := 1; seq <= 500; seq++ {
				all.WriteString(entry(seq))
			}
			d.S.Runner.(*systest.FakeRunner).On("journalctl").Prints(all.String())
			a := Handle(context.Background(), d, Must("journal.read"), Request{ID: goodID, Args: json.RawMessage(`{"lines":500}`)})
			if !a.OK || len(a.Result.(JournalRead).Entries) != 500 {
				t.Fatalf("%q: %+v", worst, a.Error)
			}
			if n := len(a.Line()); n > limit {
				t.Errorf("%q: journal.read's answer is %d bytes, the web reads %d", worst, n, limit)
			}
		}
		r := &systest.FakeRunner{}
		r.On("journalctl").Once().Prints(entry(1))
		r.On("journalctl").Once().Prints("")
		d.S.Runner = r
		out := newLines()
		HandleStream(context.Background(), d, Must("journal.follow"), Request{ID: goodID,
			Args: json.RawMessage(`{"after":"s=632d28cecf54408c843f9b7e92642589;i=0"}`)}, out)
		for _, line := range out.all() {
			if len(line) > streamLine {
				t.Errorf("%q: a stream line of %d bytes, the web reads %d", worst, len(line), streamLine)
			}
		}
	}
}

// No harness is a state: the journal of a box whose configuration names none reads agentd and the web, never a
// harness's unit, and its harness unit asked alone reads nothing.
func TestTheJournalOfABoxWithNoHarnessNamesNone(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	d = webDeps(d)
	if err := os.WriteFile(d.P.ConfigDeployed, []byte(`{"extensions": {}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := d.S.Runner.(*systest.FakeRunner)
	r.On("journalctl").Prints("")
	if a := Handle(context.Background(), d, Must("journal.read"), Request{ID: goodID, Args: json.RawMessage(`{}`)}); !a.OK {
		t.Fatalf("%s", a.Line())
	}
	if calls := r.Calls(); len(calls) != 1 || !strings.HasSuffix(calls[0], " -u abox-agentd.service -u abox-web.service -n 100") ||
		strings.Contains(calls[0], "opencode") {
		t.Errorf("the default with no harness: %q", calls)
	}
}

// DoStream runs a stream in this process (abox ask on the box): its events in turn; emit's error ends the operation's
// context; an operation that does not stream is refused.
func TestDoStreamRunsAStreamInThisProcess(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	op := &Op{Name: "x.follow", Timeout: time.Minute, Decode: strict[NoArgs],
		Stream: func(ctx context.Context, _ Deps, _ any, emit func(any) error) error {
			for i := 0; ; i++ {
				if err := emit(i); err != nil {
					if ctx.Err() == nil {
						t.Error("emit's error did not end the context")
					}
					return err
				}
			}
		}}
	var got []any
	err := DoStream(context.Background(), d, op, NoArgs{}, func(ev any) error {
		if got = append(got, ev); len(got) == 3 {
			return errors.New("gone")
		}
		return nil
	})
	if err == nil || fmt.Sprint(got) != "[0 1 2]" {
		t.Errorf("%v %v", got, err)
	}
	if err := DoStream(context.Background(), d, Must("auth.status"), NoArgs{}, nil); KindOf(err) != KindBadRequest {
		t.Errorf("a plain operation: %v", err)
	}
}
