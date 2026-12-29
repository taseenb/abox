package sys_test

import (
	"context"
	"errors"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
	"testing"
	"time"
)

func TestWebHealth(t *testing.T) {
	for _, c := range []struct {
		name  string
		rule  func(*systest.FakeRule)
		ok    bool
		verss string
	}{
		{"ok with a version", func(r *systest.FakeRule) { r.Prints("200\n" + `{"ok":true,"version":"1.2.3"}`) }, true, "1.2.3"},
		{"ok without one", func(r *systest.FakeRule) { r.Prints("200\n" + `{"ok":true}`) }, true, ""},
		{"a false version", func(r *systest.FakeRule) { r.Prints("200\n" + `{"ok":true,"version":false}`) }, true, ""},
		{"not ok", func(r *systest.FakeRule) { r.Prints("200\n" + `{"ok":false}`) }, false, ""},
		{"not JSON", func(r *systest.FakeRule) { r.Prints("200\nnope") }, false, ""},
		{"an error status (curl -f)", func(r *systest.FakeRule) { r.Prints("503\n" + `{"ok":true}`) }, false, ""},
		{"no answer", func(r *systest.FakeRule) { r.Exits(7) }, false, ""},
		{"cannot ask", func(r *systest.FakeRule) { r.Fails(errors.New("no stub")) }, false, ""},
	} {
		f := &systest.FakeRunner{}
		c.rule(f.On(sys.StubHTTPProgram, "GET", "http://127.0.0.1:49381/healthz", "--max-time", "2"))
		ok, vers := sys.WebHealth(context.Background(), sys.StubHTTP{Runner: f}, 49381)
		if ok != c.ok || vers != c.verss {
			t.Errorf("%s: %v %q, want %v %q", c.name, ok, vers, c.ok, c.verss)
		}
	}
}

func TestWaitWebHealth(t *testing.T) {
	f := &systest.FakeRunner{}
	f.On(sys.StubHTTPProgram, "GET").Prints("200\n" + `{"ok":true}`)
	if !sys.WaitWebHealth(context.Background(), sys.StubHTTP{Runner: f}, 49381, time.Second) {
		t.Error("a healthy server did not answer")
	}
	g := &systest.FakeRunner{}
	g.On(sys.StubHTTPProgram, "GET").Exits(7)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if sys.WaitWebHealth(ctx, sys.StubHTTP{Runner: g}, 49381, time.Hour) {
		t.Error("a cancelled wait reported healthy")
	}
}

// The web port counts as held only when systemd's socket is active and listens on 127.0.0.1:PORT alone.
func TestWebSocketHolds(t *testing.T) {
	for _, c := range []struct{ out, why string }{
		{"ActiveState=active\nListen=127.0.0.1:49381 (Stream)\n", ""},
		{"Listen=127.0.0.1:49381 (Stream)\nActiveState=failed\n", "abox-web.socket is failed"},
		{"ActiveState=active\nListen=127.0.0.1:50123 (Stream)\n", "abox-web.socket listens on 127.0.0.1:50123, not 127.0.0.1:49381"},
		{"ActiveState=active\nListen=127.0.0.1:49381 (Stream)\nListen=0.0.0.0:49381 (Stream)\n", "abox-web.socket listens on 127.0.0.1:49381, 0.0.0.0:49381, not 127.0.0.1:49381"},
		{"ActiveState=active\n", "abox-web.socket listens on nothing, not 127.0.0.1:49381"},
	} {
		r := &systest.FakeRunner{}
		r.On("systemctl", "show", "-p", "ActiveState", "-p", "Listen", "abox-web.socket").Prints(c.out)
		held, why := sys.WebSocketHolds(context.Background(), r, 49381)
		if held != (c.why == "") || why != c.why {
			t.Errorf("%q: %v %q, want %q", c.out, held, why, c.why)
		}
	}
	r := &systest.FakeRunner{}
	r.On("systemctl").Exits(1)
	if held, why := sys.WebSocketHolds(context.Background(), r, 49381); held || why != "systemctl cannot say what abox-web.socket listens on" {
		t.Errorf("%v %q", held, why)
	}
}
