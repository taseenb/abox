package ui

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/taseenb/abox/cli/internal/render"
)

// Frame is the spinner's interval on a terminal.
const Frame = 80 * time.Millisecond

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// clearLine returns to the line's start and erases it.
const clearLine = "\r\x1b[2K"

// StepsOptions says where a command's steps go.
type StepsOptions struct {
	// Out takes the finished lines (nil: none, as under --json); Paint colours them.
	Out   io.Writer
	Paint Paint
	// Term is the terminal the spinner draws on (nil: no spinner); TermPaint colours it, Width (nil or 0: unbounded)
	// bounds its line.
	Term      io.Writer
	TermPaint Paint
	Width     func() int
	// Relay, set instead of Term, sends the spinner's starts and stops to a client, whose terminal draws it (Decode).
	Relay io.Writer
	Now   func() time.Time
	// Tick starts the frames' clock and returns its channel and its stop; nil draws a frame only on each start (tests
	// draw the others). NewTicker is the real one.
	Tick func() (<-chan time.Time, func())
}

// NewTicker is a real Frame ticker, for StepsOptions.Tick.
func NewTicker() (<-chan time.Time, func()) {
	t := time.NewTicker(Frame)
	return t.C, t.Stop
}

// Steps shows a command's steps. On a terminal a spinner with the step's words runs while it lasts, replaced by
// "✓ words (1.2 s)" or "✗ words"; without one, a plain line per finished step, no animation and no control character.
// A wait (Step.Stop) leaves no line. Text written through Writer clears the spinner first, so nothing is drawn over.
type Steps struct {
	o     StepsOptions
	mu    sync.Mutex
	stack []*Step
	drawn bool // a frame is on the terminal's current line
	// open: the last text through Writer ended mid-line (a prompt): no frame is drawn over it
	open bool
	// held: Holds not yet released (a prompt written to the terminal by other means): no frame is drawn
	held   int
	frame  int
	failed bool
	stop   func()
	done   chan struct{}
}

func NewSteps(o StepsOptions) *Steps {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Steps{o: o}
}

// Failed: a step ended with Fail.
func (s *Steps) Failed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failed
}

// Animated: a spinner runs (here or on a client's terminal), so finished lines say how long they took.
func (s *Steps) Animated() bool { return s.o.Term != nil || s.o.Relay != nil }

// Step is one running step; end it once with Done, Fail, Warn or Stop.
type Step struct {
	s     *Steps
	words string
	start time.Time
	ended bool
}

// Start shows words while the step runs.
func (s *Steps) Start(words string) *Step {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := &Step{s: s, words: render.Line(words), start: s.o.Now()}
	s.stack = append(s.stack, st)
	if s.o.Relay != nil {
		_, _ = io.WriteString(s.o.Relay, eventStart+st.words+"\n")
	}
	if s.o.Term != nil {
		s.drawLocked()
		s.tickLocked()
	}
	return st
}

// Done ends the step with "✓ words".
func (st *Step) Done(words string) { st.end(OK, words, true) }

// Fail ends the step with "✗ words".
func (st *Step) Fail(words string) { st.end(Fail, words, true) }

// Warn ends the step with "! words".
func (st *Step) Warn(words string) { st.end(Warn, words, true) }

// Stop ends a wait: the spinner goes, no line stays.
func (st *Step) Stop() { st.end(OK, "", false) }

func (st *Step) end(m Mark, words string, line bool) {
	s := st.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if st.ended {
		return
	}
	st.ended = true
	s.failed = s.failed || m == Fail
	for i, o := range s.stack {
		if o == st {
			s.stack = append(s.stack[:i], s.stack[i+1:]...)
			break
		}
	}
	s.clearLocked()
	if s.o.Relay != nil {
		_, _ = io.WriteString(s.o.Relay, eventStop+"\n")
	}
	if line {
		took := ""
		if s.Animated() {
			took = " " + s.o.Paint.Muted("("+Took(s.o.Now().Sub(st.start))+")")
		}
		s.lineLocked(m, words, took)
	}
	if len(s.stack) == 0 {
		s.stopLocked()
		return
	}
	s.drawLocked()
}

// Say writes a line with nothing to wait for.
func (s *Steps) Say(m Mark, words string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearLocked()
	s.lineLocked(m, words, "")
	s.drawLocked()
}

func (s *Steps) lineLocked(m Mark, words, took string) {
	if s.o.Out == nil {
		return
	}
	_, _ = io.WriteString(s.o.Out, s.o.Paint.Mark(m)+" "+render.Line(words)+took+"\n")
}

// Writer is w whose writes first clear the spinner (it comes back on the next frame, after a whole line).
func (s *Steps) Writer(w io.Writer) io.Writer {
	if s.o.Term == nil {
		return w
	}
	return writerFunc(func(p []byte) (int, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.clearLocked()
		n, err := w.Write(p)
		if len(p) > 0 {
			s.open = p[len(p)-1] != '\n'
		}
		return n, err
	})
}

// Hold clears the spinner and draws no frame until release (once; Holds nest): a prompt written straight to the
// terminal (sudo's password on /dev/tty) is not drawn over. release draws the spinner again on the line below.
func (s *Steps) Hold() (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearLocked()
	s.held++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.held--
			s.drawLocked()
		})
	}
}

type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// Close ends the frames and clears the spinner; a step still running leaves no line.
func (s *Steps) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearLocked()
	if s.o.Relay != nil {
		for range s.stack {
			_, _ = io.WriteString(s.o.Relay, eventStop+"\n")
		}
	}
	s.stack = nil
	s.stopLocked()
}

// tick draws the next frame.
func (s *Steps) tick() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frame++
	s.drawLocked()
}

func (s *Steps) drawLocked() {
	if s.o.Term == nil || len(s.stack) == 0 || s.open || s.held > 0 {
		return
	}
	words := s.stack[len(s.stack)-1].words
	if s.o.Width != nil {
		if w := s.o.Width(); w > 2 {
			words = Cut(words, w-3)
		}
	}
	_, _ = io.WriteString(s.o.Term, clearLine+s.o.TermPaint.Accent(spinner[s.frame%len(spinner)])+" "+words)
	s.drawn = true
}

func (s *Steps) clearLocked() {
	if s.drawn {
		_, _ = io.WriteString(s.o.Term, clearLine)
		s.drawn = false
	}
}

func (s *Steps) tickLocked() {
	if s.o.Tick == nil || s.stop != nil {
		return
	}
	ch, stop := s.o.Tick()
	done := make(chan struct{})
	s.stop, s.done = stop, done
	go func() {
		for {
			select {
			case <-ch:
				s.tick()
			case <-done:
				return
			}
		}
	}()
}

func (s *Steps) stopLocked() {
	if s.stop == nil {
		return
	}
	s.stop()
	close(s.done)
	s.stop, s.done = nil, nil
}

// Took is a step's duration: "0.4 s", "12 s", "2 min 5 s".
func Took(d time.Duration) string {
	switch sec := d.Seconds(); {
	case sec < 10:
		return fmt.Sprintf("%.1f s", math.Max(sec, 0))
	case sec < 60:
		return fmt.Sprintf("%d s", int(math.Round(sec)))
	default:
		m := int(sec) / 60
		return fmt.Sprintf("%d min %d s", m, int(sec)-60*m)
	}
}

// The relay: a command run on a box for a client whose standard error is a terminal (--client-term) writes its
// spinner's starts and stops on its raw standard error, one line each after the record separator, which no other box
// text can hold (the box's safe writer turns it into "?"). The client's Decode draws the spinner on its own terminal.
const (
	eventMark  = "\x1e" + "abox-progress "
	eventStart = eventMark + "start "
	eventStop  = eventMark + "stop"
)

// Decode is w for a box's standard error relayed to this terminal: the relay's events drive s (its spinner), every
// other byte goes to w, the spinner cleared first. Text passes at once, events whole.
func Decode(w io.Writer, s *Steps) io.Writer {
	return &decoder{w: s.Writer(w), s: s}
}

type decoder struct {
	w       io.Writer
	s       *Steps
	event   bytes.Buffer
	inEvent bool
	running []*Step
}

func (d *decoder) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if d.inEvent {
			i := bytes.IndexByte(p, '\n')
			if i < 0 {
				d.event.Write(p)
				break
			}
			d.event.Write(p[:i])
			p = p[i+1:]
			d.inEvent = false
			d.handle(d.event.String())
			d.event.Reset()
			continue
		}
		i := bytes.IndexByte(p, eventMark[0])
		if i < 0 {
			if _, err := d.w.Write(p); err != nil {
				return 0, err
			}
			break
		}
		if i > 0 {
			if _, err := d.w.Write(p[:i]); err != nil {
				return 0, err
			}
		}
		d.inEvent, p = true, p[i:]
	}
	return n, nil
}

func (d *decoder) handle(line string) {
	switch {
	case strings.HasPrefix(line, eventStart):
		d.running = append(d.running, d.s.Start(strings.TrimPrefix(line, eventStart)))
	case line == eventStop:
		if k := len(d.running); k > 0 {
			d.running[k-1].Stop()
			d.running = d.running[:k-1]
		}
	default:
		_, _ = d.w.Write([]byte(render.Line(line) + "\n")) // not an event: shown as text, made safe
	}
}
