package ops

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/taseenb/abox/cli/internal/flow"
)

// A streaming answer: an event line per event, a beat line after a quiet beat (so a dead peer shows within one), then
// one final line, the only one with "ok".

// StreamTimeout stays a minute under the helper unit's RuntimeMaxSec.
const StreamTimeout = 25 * time.Minute

var streamBeat = 15 * time.Second

type StreamEnd struct {
	End string `json:"end"`
}

type streamLine struct {
	ID    string `json:"id"`
	Event any    `json:"event,omitempty"`
	Beat  bool   `json:"beat,omitempty"`
}

type lineWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lineWriter) line(v any) error {
	b, err := lineOf(v)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, err = l.w.Write(append(b, '\n'))
	return err
}

// HandleStream answers a Stream op as the web's helper does: a beat line after streamBeat of quiet.
func HandleStream(ctx context.Context, d Deps, op *Op, r Request, out io.Writer) Answer {
	return HandleStreamBeat(ctx, d, op, r, out, streamBeat)
}

// HandleStreamBeat is HandleStream with a beat after every quiet beat: `abox admin op`'s each second, so a client's
// going (sshd closes its output) is found within one and ends the operation.
func HandleStreamBeat(ctx context.Context, d Deps, op *Op, r Request, out io.Writer, beat time.Duration) Answer {
	if op.Stream == nil {
		return Fail(r.ID, BadRequest("%s is not a streaming operation", op.Name))
	}
	if d.Actor.Ask && !op.Proposed {
		return Fail(r.ID, Refused("%s is not a change an answer may propose", op.Name))
	}
	if d.Actor.LoginAt.After(d.S.Now().Add(loginSkew)) {
		return Fail(r.ID, BadRequest("the request's login time is in the future"))
	}
	args, err := op.Decode(r.Args)
	if err != nil {
		return Fail(r.ID, err)
	}
	life, cancelLife := context.WithTimeout(ctx, op.Timeout)
	defer cancelLife()
	ctx, cancel := context.WithCancel(life)
	defer cancel()
	w := &lineWriter{w: out}
	wrote := make(chan struct{}, 1)
	stop := make(chan struct{})
	var beats sync.WaitGroup
	beats.Add(1)
	go func() {
		defer beats.Done()
		timer := time.NewTimer(beat)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-wrote:
				timer.Reset(beat)
			case <-timer.C:
				if err := w.line(streamLine{ID: r.ID, Beat: true}); err != nil {
					cancel() // the peer went
					return
				}
				timer.Reset(beat)
			}
		}
	}()
	emit := func(ev any) error {
		if err := w.line(streamLine{ID: r.ID, Event: ev}); err != nil {
			cancel()
			return err
		}
		select {
		case wrote <- struct{}{}:
		default:
		}
		return nil
	}
	err = op.Stream(flow.InOperation(ctx), d, args, emit)
	close(stop)
	beats.Wait()
	if errors.Is(life.Err(), context.DeadlineExceeded) {
		return Answer{ID: r.ID, OK: true, Result: StreamEnd{End: "timeout"}}
	}
	if err != nil {
		return Fail(r.ID, err)
	}
	if ctx.Err() != nil {
		return Fail(r.ID, errors.New("the stream ended because its peer went away"))
	}
	return Answer{ID: r.ID, OK: true, Result: StreamEnd{End: "done"}}
}
