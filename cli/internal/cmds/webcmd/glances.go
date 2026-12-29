package webcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// glances follows what each box says of itself (box.glance), for the page of all the boxes: one read for each box over
// the SSH connection that this client keeps, while the page asks. Nothing here asks the person for anything, and nothing
// that a box says goes to another box.
type glances struct {
	w     *web
	token string // the page asks with it
	e     *cli.Env
	ctx   context.Context

	work sync.WaitGroup

	mu     sync.Mutex
	order  []string
	of     map[string]*glanced
	asked  time.Time          // when the page last asked
	end    context.CancelFunc // of the reads; nil: none goes on
	closed bool
	change chan struct{} // closed at each change, and then another
}

// glanced is one box as it was last heard. The fields after again are under glances.mu.
type glanced struct {
	box   remote.Box
	again chan struct{}

	state string
	place string
	says  *box.Glance
	heard time.Time // its last line
	fresh bool      // since the page looks again: it said something, or it is known why not
}

// A box's state for the page.
const (
	glanceAsking = "asking" // nothing is known yet
	glanceOn     = "on"
	glanceAway   = "away"   // it does not answer
	glanceUnread = "unread" // it answers, and would ask the person for something
	glanceOld    = "old"    // its abox does not know the question, or this one not its answer
)

const (
	glanceBoxes = 16
	// glanceLine bounds a line of a box: its glance, and the stream's words around it.
	glanceLine = box.GlanceMax + 1<<10
)

// Variables for the tests.
var (
	glanceUnasked = 20 * time.Second // with no question of the page for so long, the reads end
	glanceQuiet   = 15 * time.Second // a box says a beat each second
	glanceFirst   = 3 * time.Second  // how long an answer waits for boxes that have said nothing yet
	glanceRetry   = 10 * time.Second
)

func (w *web) newGlances(ctx context.Context, e *cli.Env) *glances {
	return &glances{w: w, e: e, ctx: ctx, of: map[string]*glanced{}, change: make(chan struct{})}
}

// again reads a box that was given up: a login just worked, so its password is known.
func (g *glances) again(name string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if one := g.of[name]; one != nil {
		select {
		case one.again <- struct{}{}:
		default:
		}
	}
}

// said changes what is known, and wakes an answer that waits for it.
func (g *glances) said(change func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	change()
	close(g.change)
	g.change = make(chan struct{})
}

// look starts the reads, or keeps them for as long as the page asks. The list is read each time: another terminal, or a
// box's own page, changes it.
func (g *glances) look() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked = time.Now()
	if g.closed {
		return
	}
	_ = g.w.client.Resolver().Reload() // on an error the list is as it was
	boxes, _ := g.w.client.Boxes()
	boxes = boxes[:min(len(boxes), glanceBoxes)]
	going := g.end != nil
	if going {
		if g.reads(boxes) {
			return
		}
		g.end()
	}
	ctx, end := context.WithCancel(g.ctx)
	g.end = end
	was := g.of
	g.order, g.of = nil, map[string]*glanced{}
	for _, b := range boxes {
		one := was[b.Name]
		if one == nil || one.box != b {
			one = &glanced{state: glanceAsking}
		}
		// a read that was ended may still hold the old one
		one = &glanced{box: b, again: make(chan struct{}, 1), state: one.state, place: one.place, says: one.says, heard: one.heard,
			fresh: going && one.fresh}
		g.order, g.of[b.Name] = append(g.order, b.Name), one
		g.work.Go(func() { g.follow(ctx, one) })
	}
	g.work.Go(func() { g.until(ctx) })
}

// reads: whether these are the boxes that are read now.
func (g *glances) reads(boxes []remote.Box) bool {
	return slices.EqualFunc(g.order, boxes, func(name string, b remote.Box) bool { return g.of[name].box == b })
}

// close ends the reads for good, and waits for them: none of their connections outlives the command.
func (g *glances) close() {
	g.mu.Lock()
	g.closed = true
	if g.end != nil {
		g.end()
	}
	g.mu.Unlock()
	g.work.Wait()
}

// until ends the reads when the page has stopped asking.
func (g *glances) until(ctx context.Context) {
	tick := time.NewTicker(glanceUnasked / 10)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		g.mu.Lock()
		// ended already: g.end is of the reads after these
		over := ctx.Err() == nil && time.Since(g.asked) > glanceUnasked
		if over {
			g.end()
			g.end = nil
		}
		g.mu.Unlock()
		if over {
			return
		}
	}
}

func (g *glances) follow(ctx context.Context, one *glanced) {
	if place := remote.PlaceOf(ctx, g.e.Session, one.box); place != one.place {
		g.said(func() { one.place = place })
	}
	for {
		state, rest := g.read(ctx, one)
		if ctx.Err() != nil {
			return
		}
		if state != "" {
			g.said(func() { one.state, one.fresh = state, true })
		}
		select {
		case <-ctx.Done():
			return
		case <-one.again:
		case <-time.After(rest):
		}
	}
}

// read follows the box until it ends: what the box is then ("": as it was), and how long to leave it.
func (g *glances) read(ctx context.Context, one *glanced) (state string, rest time.Duration) {
	const never = 24 * time.Hour // until a login works, or the page looks again
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lines := &glanceLines{cancel: cancel, hear: func(says *box.Glance) {
		g.said(func() {
			one.heard = time.Now()
			if says != nil {
				one.says, one.state, one.fresh = says, glanceOn, true
			}
		})
	}}
	var needs atomic.Bool
	s := g.e.Session
	s.In, s.Out, s.Err, s.TermOut, s.TermErr = nil, io.Discard, io.Discard, io.Discard, io.Discard
	s.Prompt = unanswered{&needs}
	_ = g.w.client.Stream(ctx, s, remote.Request{From: g.e, Box: one.box, Verb: []string{"admin", "op"}, Args: []string{"box.glance"},
		Root: true, Stdin: strings.NewReader("{}\n"), StdinApart: true, Unattended: true}, lines)
	switch {
	case lines.strange:
		return glanceOld, never
	case needs.Load():
		return glanceUnread, never
	case lines.any: // it was read: the way was lost, or the read had its time
		return "", min(time.Second, glanceRetry)
	}
	if remote.ReachOf(ctx, s, one.box) != remote.ReachNo {
		return glanceUnread, 6 * glanceRetry // ssh would ask, or the box has no abox, or it is behind another host and only a login can tell
	}
	return glanceAway, glanceRetry
}

// unanswered asks nobody, and remembers that a password was wanted.
type unanswered struct{ needed *atomic.Bool }

func (unanswered) Ask(string) (string, error) { return "", sys.ErrNoTerminal }

func (p unanswered) Password(string) (secret.Secret, error) {
	p.needed.Store(true)
	return secret.Secret{}, sys.ErrNoTerminal
}

// glanceLines takes the stream apart: hear has each glance, and nil for a beat. A line that is too long, or none of the
// stream's, ends the read.
type glanceLines struct {
	cancel       context.CancelFunc
	hear         func(*box.Glance)
	rest         []byte
	any, strange bool
}

var errStrange = errors.New("not an answer that this abox reads")

func (l *glanceLines) Write(p []byte) (int, error) {
	if l.strange {
		return 0, errStrange
	}
	l.rest = append(l.rest, p...)
	for {
		line, rest, whole := bytes.Cut(l.rest, []byte("\n"))
		if len(line) > glanceLine || (whole && !l.line(line)) {
			l.strange = true
			l.cancel()
			return 0, errStrange
		}
		if !whole {
			return len(p), nil
		}
		l.rest = append([]byte(nil), rest...)
	}
}

func (l *glanceLines) line(line []byte) bool {
	var one struct {
		Event json.RawMessage `json:"event"`
		Beat  bool            `json:"beat"`
		OK    *bool           `json:"ok"`
	}
	if json.Unmarshal(line, &one) != nil {
		return false
	}
	switch {
	case one.Beat:
		l.hear(nil)
	case one.OK != nil:
		return *one.OK || l.any // refused at once: "no operation box.glance". Later it is the end of the read
	default:
		says, err := box.ReadGlance(one.Event)
		if err != nil {
			return false
		}
		l.hear(&says)
	}
	l.any = true
	return true
}

// allSay is the page's answer.
type allSay struct {
	Now   string   `json:"now"`
	Boxes []oneSay `json:"boxes"`
}

type oneSay struct {
	Name  string `json:"name"`
	Place string `json:"place,omitempty"`
	State string `json:"state"`
	// Seen is when it last said something, of a box that is away.
	Seen string      `json:"seen,omitempty"`
	Says *box.Glance `json:"says,omitempty"`
}

// say is what is known of the boxes now. After a time with no page, it first waits for the boxes: what they said before
// is not how they are.
func (g *glances) say(ctx context.Context) allSay {
	g.look()
	first := time.After(glanceFirst)
	for {
		g.mu.Lock()
		all, change := true, g.change
		for _, one := range g.of {
			all = all && one.fresh
		}
		g.mu.Unlock()
		if !all {
			select {
			case <-ctx.Done():
			case <-first:
			case <-change:
				continue
			}
		}
		break
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	out := allSay{Now: time.Now().UTC().Format(time.RFC3339), Boxes: []oneSay{}}
	for _, name := range g.order {
		one := g.of[name]
		say := oneSay{Name: name, Place: one.place, State: one.state}
		switch {
		case !one.fresh:
			say.State = glanceAsking
		case one.state == glanceOn && time.Since(one.heard) > glanceQuiet:
			say.State = glanceAway
		}
		switch {
		case say.State == glanceOn:
			say.Says = one.says
		case say.State == glanceAway && !one.heard.IsZero():
			say.Seen = one.heard.UTC().Format(time.RFC3339)
		}
		out.Boxes = append(out.Boxes, say)
	}
	return out
}
