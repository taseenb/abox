package remote

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// A failing report keeps its answer: `doctor --json` exits 1 on a failed check, and its JSON is the point.
func TestAFailingDecodeKeepsWhatTheBoxPrinted(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Prints(`{"fail":1}` + "\n").Exits(1)
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"doctor"}, Mode: ModeDecode})
	var re *RemoteError
	if !errors.As(err, &re) || re.Code != 1 || string(re.Stdout) != `{"fail":1}`+"\n" {
		t.Fatalf("%#v", err)
	}
	r = newRig(nil)
	r.runner.OnCmd(anySSH).Prints("text\n").Exits(1)
	_, err = r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"status"}, Mode: ModePassthrough})
	if !errors.As(err, &re) || re.Stdout != nil || r.out.String() != "text\n" {
		t.Fatalf("%#v out=%q", err, r.out.String())
	}
}

type streamRunner struct {
	lines   string
	started chan struct{}
	mu      sync.Mutex
	cmds    []sys.Cmd
}

func (s *streamRunner) Run(ctx context.Context, c sys.Cmd) (sys.Result, error) {
	s.mu.Lock()
	s.cmds = append(s.cmds, c)
	s.mu.Unlock()
	if _, err := c.Stdout.Write([]byte(s.lines)); err != nil {
		return sys.Result{}, err
	}
	close(s.started)
	<-ctx.Done()
	return sys.Result{}, ctx.Err()
}

func (s *streamRunner) Start(context.Context, sys.Cmd) (sys.Process, error) {
	return nil, errors.New("not started")
}

func TestAStreamEndsWithItsContext(t *testing.T) {
	r := newRig(nil)
	runner := &streamRunner{lines: "one\ntwo\n", started: make(chan struct{})}
	r.sess.Runner = runner
	var sink bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- r.x.Stream(ctx, r.sess, Request{Box: prod, Verb: []string{"journal"}, Args: []string{"-f"}, Mode: ModeDecode}, &sink)
	}()
	<-runner.started
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("a stream ended by its context: %v", err)
	}
	if sink.String() != "one\ntwo\n" || r.out.Len() != 0 {
		t.Errorf("sink %q, the session's stdout %q", sink.String(), r.out.String())
	}
	if got := runner.cmds[0].Args[len(runner.cmds[0].Args)-1]; got != "abox journal -f" || strings.Contains(got, "--json") {
		t.Errorf("remote command %q", got)
	}
}

func TestAStreamCutByItsDeadlineSaysSo(t *testing.T) {
	r := newRig(nil)
	runner := &streamRunner{lines: "one\n", started: make(chan struct{})}
	r.sess.Runner = runner
	var sink bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := r.x.Stream(ctx, r.sess, Request{Box: prod, Verb: []string{"journal"}}, &sink); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%v", err)
	}
}

func TestAStreamThatFailsIsAnError(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Exits(1).Complains("journalctl: no such unit\n")
	var sink bytes.Buffer
	err := r.x.Stream(context.Background(), r.sess, Request{Box: prod, Verb: []string{"journal"}}, &sink)
	var re *RemoteError
	if !errors.As(err, &re) || re.Code != 1 {
		t.Fatalf("%v", err)
	}
}
