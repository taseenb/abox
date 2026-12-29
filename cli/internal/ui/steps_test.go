package ui

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// clock is a test clock: each call to now returns the same time until advanced.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newClock() *clock { return &clock{t: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)} }

// Without a terminal: one plain line per finished step, no animation, no control character, no duration.
func TestStepsWithoutATerminalArePlainLines(t *testing.T) {
	var out bytes.Buffer
	c := newClock()
	s := NewSteps(StepsOptions{Out: &out, Paint: plain, Now: c.now})
	st := s.Start("Applying the configuration")
	c.add(1200 * time.Millisecond)
	st.Done("Applied · OpenCode restarted")
	s.Start("Asking the harness").Stop()
	s.Say(Warn, "deepseek has no key: abox provider login deepseek")
	s.Start("Testing the key").Fail("the key failed its test")
	s.Close()
	want := "✓ Applied · OpenCode restarted\n! deepseek has no key: abox provider login deepseek\n✗ the key failed its test\n"
	if out.String() != want {
		t.Errorf("got %q\nwant %q", out.String(), want)
	}
	if s.Animated() {
		t.Error("no terminal, yet animated")
	}
}

// On a terminal: a frame per tick, the spinner cleared before the finished line, which says how long it took.
func TestStepsOnATerminalSpin(t *testing.T) {
	var term bytes.Buffer
	c := newClock()
	s := NewSteps(StepsOptions{Out: &term, Paint: plain, Term: &term, TermPaint: plain, Now: c.now, Width: func() int { return 20 }})
	st := s.Start("Testing deepseek's key on deepseek/deepseek-flash")
	s.tick()
	s.tick()
	c.add(1200 * time.Millisecond)
	st.Done("deepseek's key works")
	got := term.String()
	frames := strings.Split(got, clearLine)
	if len(frames) < 4 || frames[1] != "⠋ Testing deepseek…" || !strings.HasPrefix(frames[2], "⠙ ") || !strings.HasPrefix(frames[3], "⠹ ") {
		t.Fatalf("frames: %q", frames)
	}
	if w := ansi.StringWidth(frames[1]); w > 20 {
		t.Errorf("a frame wider than the terminal: %d %q", w, frames[1])
	}
	if !strings.HasSuffix(got, clearLine+"✓ deepseek's key works (1.2 s)\n") {
		t.Errorf("the finished line: %q", got)
	}
	// text written meanwhile clears the frame first; a prompt (no line end) is not drawn over
	term.Reset()
	st = s.Start("Applying")
	w := s.Writer(&term)
	_, _ = w.Write([]byte("abox: warning: careful\n"))
	s.tick()
	_, _ = w.Write([]byte("Password: "))
	s.tick()
	st.Stop()
	s.Close()
	if want := clearLine + "⠹ Applying" + clearLine + "abox: warning: careful\n" + clearLine + "⠸ Applying" + clearLine + "Password: "; term.String() != want {
		t.Errorf("got  %q\nwant %q", term.String(), want)
	}
}

// A hold clears the spinner and draws no frame until its release (sudo's prompt on /dev/tty stays readable); the
// release draws again, once.
func TestAHoldKeepsTheSpinnerOffAPrompt(t *testing.T) {
	var term bytes.Buffer
	s := NewSteps(StepsOptions{Term: &term, TermPaint: plain, Now: newClock().now})
	st := s.Start("Asking abox")
	release := s.Hold()
	s.tick()
	s.tick()
	if want := clearLine + "⠋ Asking abox" + clearLine; term.String() != want {
		t.Fatalf("held: got %q\nwant %q", term.String(), want)
	}
	release()
	release()
	s.tick()
	st.Stop()
	s.Close()
	if want := clearLine + "⠋ Asking abox" + clearLine + clearLine + "⠹ Asking abox" + clearLine + "⠸ Asking abox" + clearLine; term.String() != want {
		t.Errorf("released: got %q\nwant %q", term.String(), want)
	}
}

// Steps nest: the inner one's words show until it ends, then the outer one's again.
func TestStepsNest(t *testing.T) {
	var term, out bytes.Buffer
	s := NewSteps(StepsOptions{Out: &out, Paint: plain, Term: &term, TermPaint: plain})
	outer := s.Start("Logging in")
	inner := s.Start("Testing the key")
	inner.Done("the key works")
	s.tick()
	outer.Done("key sealed")
	inner.Done("again") // a second end says nothing
	if !strings.HasSuffix(term.String(), "⠙ Logging in"+clearLine) {
		t.Errorf("term %q", term.String())
	}
	if out.String() != "✓ the key works (0.0 s)\n✓ key sealed (0.0 s)\n" {
		t.Errorf("out %q", out.String())
	}
}

// A real ticker draws frames by itself, and stops with the last step.
func TestStepsTickByThemselves(t *testing.T) {
	ticks := make(chan time.Time)
	stopped := make(chan struct{})
	var term syncBuffer
	s := NewSteps(StepsOptions{Term: &term, TermPaint: plain,
		Tick: func() (<-chan time.Time, func()) { return ticks, func() { close(stopped) } }})
	st := s.Start("Waiting")
	ticks <- time.Time{}
	ticks <- time.Time{} // the second send returns once the first tick was drawn
	st.Stop()
	<-stopped
	if strings.Count(term.String(), "Waiting") < 2 {
		t.Errorf("term %q", term.String())
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// The box relays its spinner as events on its raw standard error; the client draws it and passes the rest on, safe.
func TestTheRelayDrawsTheBoxsSpinnerHere(t *testing.T) {
	var boxErr, boxOut bytes.Buffer
	c := newClock()
	box := NewSteps(StepsOptions{Out: &boxOut, Paint: plain, Relay: &boxErr, Now: c.now})
	st := box.Start("Applying the configuration")
	boxErr.WriteString("abox: warning: careful\n")
	c.add(2 * time.Second)
	st.Done("Applied · nothing to restart")
	box.Start("Asking the harness").Stop()
	if !box.Animated() || boxOut.String() != "✓ Applied · nothing to restart (2.0 s)\n" {
		t.Errorf("the box's lines: %q", boxOut.String())
	}
	if strings.Count(boxErr.String(), "\x1e") != 4 {
		t.Errorf("the box's events: %q", boxErr.String())
	}

	var term, shown bytes.Buffer
	here := NewSteps(StepsOptions{Term: &term, TermPaint: plain})
	d := Decode(&shown, here)
	// the box's bytes arrive cut anywhere
	raw := boxErr.Bytes()
	for i := 0; i < len(raw); i += 7 {
		_, _ = d.Write(raw[i:min(i+7, len(raw))])
	}
	_, _ = d.Write([]byte("\x1eabox-progress bogus \x1b[2J\n"))
	if want := "abox: warning: careful\n?abox-progress bogus ?[2J\n"; shown.String() != want {
		t.Errorf("text passed on: %q, want %q", shown.String(), want)
	}
	if !strings.Contains(term.String(), "⠋ Applying the configuration") || !strings.Contains(term.String(), "⠋ Asking the harness") ||
		!strings.HasSuffix(term.String(), clearLine) {
		t.Errorf("drawn here: %q", term.String())
	}
}

func TestTook(t *testing.T) {
	for d, want := range map[time.Duration]string{400 * time.Millisecond: "0.4 s", 12 * time.Second: "12 s", 125 * time.Second: "2 min 5 s", -time.Second: "0.0 s"} {
		if got := Took(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}
