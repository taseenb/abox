package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// socketOut is the helper's stdout, the socket: a write fails once the peer goes, as EPIPE does.
type socketOut struct {
	mu    sync.Mutex
	lines []string
	gone  bool
	wrote chan string
}

func (s *socketOut) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gone {
		return 0, errors.New("write: broken pipe")
	}
	s.lines = append(s.lines, string(p))
	select {
	case s.wrote <- string(p):
	default:
	}
	return len(p), nil
}

func (s *socketOut) close() {
	s.mu.Lock()
	s.gone = true
	s.mu.Unlock()
}

type followRunner struct{ stopped chan struct{} }

func (f *followRunner) Run(ctx context.Context, c sys.Cmd) (sys.Result, error) {
	if c.Name != "journalctl" {
		return sys.Result{}, errors.New("unexpected " + c.Describe())
	}
	_, _ = io.WriteString(c.Stdout, `{"__CURSOR":"s=00;i=1","__REALTIME_TIMESTAMP":"1794995903454958","_SYSTEMD_UNIT":"abox-web.service","MESSAGE":"hello"}`+"\n")
	<-ctx.Done()
	close(f.stopped)
	return sys.Result{ExitCode: -1, Signal: "terminated"}, errors.New("journalctl: stopped: " + ctx.Err().Error())
}

func (f *followRunner) Start(context.Context, sys.Cmd) (sys.Process, error) {
	return nil, errors.New("no")
}

// The helper stops journalctl and exits 0, so no failed abox-admin@ instance is left for the doctor.
func TestAStreamEndsWhenThePeerCloses(t *testing.T) {
	h, reg, _ := helper(t)
	peer, in := io.Pipe()
	h.Env.In = peer
	out := &socketOut{wrote: make(chan string, 8)}
	h.Env.Out = out
	runner := &followRunner{stopped: make(chan struct{})}
	h.Env.Runner = runner
	exit := make(chan int, 1)
	go func() { exit <- h.Run(reg, "admin", "serve") }()
	if _, err := io.WriteString(in, line("journal.follow", "{}", time.Minute)+"\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case first := <-out.wrote:
		var ev struct {
			ID    string
			Event struct {
				Entry struct{ Unit, Message string }
			}
		}
		if err := json.Unmarshal([]byte(first), &ev); err != nil || ev.ID != "0123456789abcdef" || ev.Event.Entry.Unit != "web" || ev.Event.Entry.Message != "hello" {
			t.Fatalf("the first line %q: %v", first, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	out.close()
	_ = in.Close()
	select {
	case code := <-exit:
		if code != 0 {
			t.Errorf("exit %d: %s", code, h.Err.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the helper outlived its peer")
	}
	select {
	case <-runner.stopped:
	default:
		t.Error("journalctl was not stopped")
	}
	if !strings.Contains(h.Err.String(), "admin serve: journal.follow 0123456789abcdef for session 89abcdef") {
		t.Errorf("stderr %q", h.Err.String())
	}
}

func TestTheDoctorWritesOnlyItsAnswer(t *testing.T) {
	h, reg, _ := helper(t)
	h.Env.IsRoot = func() bool { return true }
	h.Runner.OnCmd(func(sys.Cmd) bool { return true }).Exits(1).Prints("NOISE on stdout\n").Complains("NOISE on stderr\n")
	got := ask(t, h, reg, line("doctor.report", "{}", time.Minute)+"\n")
	var a struct {
		OK     bool
		Result struct {
			OK, Warn, Plan, Fail int
			Checks               []struct{ Status, Name, Detail string }
		}
	}
	if err := json.Unmarshal([]byte(got), &a); err != nil || !a.OK || a.Result.Fail == 0 || len(a.Result.Checks) == 0 {
		t.Fatalf("%v: %s", err, got)
	}
	if lines := strings.Split(strings.TrimSuffix(h.Err.String(), "\n"), "\n"); len(lines) != 1 || lines[0] != "admin serve: doctor.report 0123456789abcdef for session 89abcdef" {
		t.Errorf("stderr: %q", h.Err.String())
	}
}
