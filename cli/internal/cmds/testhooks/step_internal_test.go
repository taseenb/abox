//go:build aboxtesthooks

package testhooks

import (
	"context"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/sys"
)

// signalDuring cancels the framework's context mid-command; apt's context must stay alive.
type signalDuring struct {
	cancel func()
	alive  bool
}

func (r *signalDuring) Run(ctx context.Context, c sys.Cmd) (sys.Result, error) {
	r.cancel()
	r.alive = ctx.Err() == nil
	return sys.Result{}, nil
}

func (r *signalDuring) Start(context.Context, sys.Cmd) (sys.Process, error) { return nil, nil }

func TestAStepsCommandOutlivesTheSignal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	spy := &signalDuring{cancel: cancel}
	st := newStep(ctx, &cli.Env{Session: sys.Session{Runner: spy, Getenv: func(string) string { return "" }}}, box.Paths{})
	defer st.done()
	if _, err := st.s.Runner.Run(st.ctx, sys.Cmd{Name: "apt-get"}); err != nil || !spy.alive {
		t.Fatalf("the running command's context was cancelled by the signal: %v", err)
	}
	if _, err := st.s.Runner.Run(st.ctx, sys.Cmd{Name: "apt-get"}); err != sys.ErrInterrupted {
		t.Fatalf("a command started after the signal: %v", err)
	}
}
