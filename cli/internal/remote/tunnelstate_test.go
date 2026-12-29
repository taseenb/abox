package remote

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// tunnelRig: prod's local port 49381 held; the session files under a short /tmp folder (a socket path's limit).
func tunnelRig(t *testing.T) *rig {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	r := newRig(map[string]string{"XDG_RUNTIME_DIR": short, "HOME": "/home/t", "USER": "t"})
	r.sess.Net = &systest.FakeNet{Held: map[int]error{49381: errors.New("address already in use")}}
	return r
}

func (r *rig) kills() []string {
	var out []string
	for _, line := range r.runner.Calls() {
		if strings.HasPrefix(line, "kill") {
			out = append(out, line)
		}
	}
	return out
}

func TestStopTunnelSaysWhenThePortStaysHeld(t *testing.T) {
	defer func(w, p time.Duration) { stopWait, stopPoll = w, p }(stopWait, stopPoll)
	stopWait, stopPoll = 30*time.Millisecond, 5*time.Millisecond
	r := tunnelRig(t)
	if _, err := WriteSession(r.sess, WebSession{PID: 5151, Box: "prod", Port: 49381, Started: "2026-11-10T10:02:00Z"}); err != nil {
		t.Fatal(err)
	}
	r.runner.On("lsof").Prints("p5151\ncabox\n") // lsof names the session's abox
	r.runner.On("ps", "-o", "comm=", "-p", "5151").Prints("abox\n")
	r.runner.On("kill") // the session does not end
	st, stopped, err := StopTunnel(context.Background(), r.sess, []Box{prod}, prod, 49381)
	if st == nil || stopped || err == nil || err.Error() != "pid 5151 still holds http://127.0.0.1:49381/ 30ms after SIGINT. To free the port, stop it in its terminal with Ctrl-C" {
		t.Fatalf("%+v %v %v", st, stopped, err)
	}
	if kills := r.kills(); len(kills) != 1 || kills[0] != "kill -s INT 5151" {
		t.Fatalf("%v", kills)
	}
}

// An abox web no session file names (an older one, or one that could not write it) is never signalled: its box is
// unknown. Nor is another box's session, nor anything else.
func TestStopTunnelSignalsOnlyTheBoxsOwnSessionOrALeftover(t *testing.T) {
	for _, c := range []struct {
		name string
		kind TunnelKind
		to   string
		set  func(r *rig)
	}{
		{"an abox web with no session file", TunnelForeground, "", func(r *rig) {
			r.runner.On("lsof").Prints("p4242\ncssh\n")
			r.runner.On("ps", "-o", "ppid=", "-p", "4242").Prints("777\n")
			r.runner.On("ps", "-o", "comm=", "-p", "777").Prints("/opt/homebrew/bin/abox\n")
		}},
		{"another box's session", TunnelForeground, "lab", func(r *rig) {
			if _, err := WriteSession(r.sess, WebSession{PID: 5151, Box: "lab", Port: 49381, Started: "x"}); err != nil {
				t.Fatal(err)
			}
			r.runner.On("lsof").Exits(1)
			r.runner.On("ps", "-o", "comm=", "-p", "5151").Prints("abox\n")
		}},
		{"a leftover lsof gives no pid number", TunnelLeftover, "", func(r *rig) { // never kill 0: the process group
			r.runner.On("lsof").Prints("p-\ncssh\n")
			r.runner.On("ps", "-o", "ppid=", "-p", "-").Prints("1\n")
		}},
		{"a leftover lsof names as pid 1", TunnelLeftover, "", func(r *rig) { // never kill 1: init, or every process
			r.runner.On("lsof").Prints("p1\ncssh\n")
			r.runner.On("ps", "-o", "ppid=", "-p", "1").Prints("1\n")
		}},
		{"someone's own ssh", TunnelOther, "", func(r *rig) {
			r.runner.On("lsof").Prints("p4242\ncssh\n")
			r.runner.On("ps", "-o", "ppid=", "-p", "4242").Prints("900\n")
			r.runner.On("ps", "-o", "comm=", "-p", "900").Prints("-zsh\n")
		}},
	} {
		r := tunnelRig(t)
		c.set(r)
		r.runner.OnCmd(anySSH).Exits(255) // no control socket answers
		r.runner.On("kill")
		st, stopped, err := StopTunnel(context.Background(), r.sess, []Box{prod}, prod, 49381)
		if st == nil || stopped || err != nil || st.Kind != c.kind || st.To != c.to || st.Own() {
			t.Errorf("%s: %+v %v %v", c.name, st, stopped, err)
		}
		if kills := r.kills(); len(kills) != 0 {
			t.Errorf("%s: %v", c.name, kills)
		}
	}
}

// Without lsof's word, a session file is believed for the words only: its pid may be another abox now.
func TestStopTunnelSignalsNothingLsofDoesNotName(t *testing.T) {
	r := tunnelRig(t)
	if _, err := WriteSession(r.sess, WebSession{PID: 5151, Box: "prod", Port: 49381, Started: "2026-11-10T10:02:00Z"}); err != nil {
		t.Fatal(err)
	}
	r.runner.On("lsof").Exits(1)
	r.runner.On("ps", "-o", "comm=", "-p", "5151").Prints("abox\n")
	r.runner.On("kill")
	st, stopped, err := StopTunnel(context.Background(), r.sess, []Box{prod}, prod, 49381)
	if st == nil || stopped || err != nil || st.Kind != TunnelForeground || st.Usable() {
		t.Fatalf("%+v %v %v", st, stopped, err)
	}
	if kills := r.kills(); len(kills) != 0 {
		t.Fatalf("signalled: %v", kills)
	}
}

// A control directory open to others is not read: its session files could be planted.
func TestASessionInADirectoryOpenToOthersIsNotBelieved(t *testing.T) {
	r := tunnelRig(t)
	if _, err := WriteSession(r.sess, WebSession{PID: 5151, Box: "prod", Port: 49381, Started: "x"}); err != nil {
		t.Fatal(err)
	}
	dir, _ := SocketPath(r.sess.Getenv, "")
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	r.runner.On("lsof").Prints("p5151\ncabox\n")
	r.runner.On("ps", "-o", "comm=", "-p", "5151").Prints("abox\n")
	if _, ok := liveSession(context.Background(), r.sess, 49381); ok {
		t.Fatal("a session in a directory open to others was believed")
	}
}

// Open to others means any bit for the group or the world, read or search alike, not only write.
func TestASessionInADirectoryOthersMayReadIsNotBelieved(t *testing.T) {
	for _, mode := range []os.FileMode{0o750, 0o705, 0o710} {
		r := tunnelRig(t)
		if _, err := WriteSession(r.sess, WebSession{PID: 5151, Box: "prod", Port: 49381, Started: "x"}); err != nil {
			t.Fatal(err)
		}
		dir, _ := SocketPath(r.sess.Getenv, "")
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
		r.runner.On("lsof").Prints("p5151\ncabox\n")
		r.runner.On("ps", "-o", "comm=", "-p", "5151").Prints("abox\n")
		if _, ok := liveSession(context.Background(), r.sess, 49381); ok {
			t.Errorf("%o: a session in a directory others may read was believed", mode)
		}
	}
}

// otherOwner: the control directory as another user would own it (a test cannot chown).
type otherOwner struct{ sys.FS }

func (f otherOwner) Lstat(path string) (fs.FileInfo, error) {
	info, err := f.FS.Lstat(path)
	if err != nil {
		return nil, err
	}
	return ownedBy{info}, nil
}

type ownedBy struct{ fs.FileInfo }

func (o ownedBy) Sys() any {
	st := *o.FileInfo.Sys().(*syscall.Stat_t)
	st.Uid = uint32(os.Getuid() + 1)
	return &st
}

// A control directory another user owns is not read, private as its mode may be: its files could be planted.
func TestASessionInADirectoryAnotherUserOwnsIsNotBelieved(t *testing.T) {
	r := tunnelRig(t)
	if _, err := WriteSession(r.sess, WebSession{PID: 5151, Box: "prod", Port: 49381, Started: "x"}); err != nil {
		t.Fatal(err)
	}
	r.runner.On("lsof").Prints("p5151\ncabox\n")
	r.runner.On("ps", "-o", "comm=", "-p", "5151").Prints("abox\n")
	if _, ok := liveSession(context.Background(), r.sess, 49381); !ok {
		t.Fatal("the rig: this user's own session was not believed")
	}
	r.sess.FS = otherOwner{r.sess.FS}
	if _, ok := liveSession(context.Background(), r.sess, 49381); ok {
		t.Fatal("a session in a directory another user owns was believed")
	}
}

// A session file is believed only under its own box's name: web-lab.json that names prod is not prod's session.
func TestASessionFileUnderAnotherBoxsNameIsNotBelieved(t *testing.T) {
	r := tunnelRig(t)
	if _, err := WriteSession(r.sess, WebSession{PID: 5151, Box: "lab", Port: 1, Started: "x"}); err != nil { // makes the directory
		t.Fatal(err)
	}
	dir, _ := SocketPath(r.sess.Getenv, "")
	if err := os.WriteFile(filepath.Join(dir, "web-lab.json"), []byte(`{"pid":5151,"box":"prod","port":49381,"started":"x"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.runner.On("lsof").Prints("p5151\ncabox\n")
	r.runner.On("ps", "-o", "comm=", "-p", "5151").Prints("abox\n")
	if ws, ok := liveSession(context.Background(), r.sess, 49381); ok {
		t.Fatalf("a session file under another box's name was believed: %+v", ws)
	}
}

// A holder that is not abox's (the user's limactl, forwarding a VM's port) is never abox's to stop: the box moves to
// a port above a box's own that no registered box holds and that is free now.
func TestAPortHeldByAnotherProgramNamesAPortToMoveTo(t *testing.T) {
	held := errors.New("address already in use")
	s := sys.Session{Net: &systest.FakeNet{Held: map[int]error{49390: held, 49392: held}}}
	boxes := []Box{{Name: "box-1", Dest: "tester@vm.example", WebPort: 49390}, {Name: "my-box", Dest: "h", WebPort: 49391}}
	if got := freeWebPort(s, boxes); got != 49393 {
		t.Fatalf("the port to move to is %d", got)
	}
	st := TunnelState{Box: "box-1", Port: 49390, Kind: TunnelOther, PID: 55210, Holder: "limactl", dest: "tester@vm.example", moveTo: 49393}
	want := "127.0.0.1:49390, box-1's local web port, is held by limactl (pid 55210), not abox. Give box-1 another port with abox remove box-1, then abox add box-1 tester@vm.example --web-port 49393"
	if got := (&PortHeld{State: st}).Error(); got != want {
		t.Fatalf("%q", got)
	}
	st.moveTo = 0
	if got := st.MoveWords(); got != "abox remove box-1, then abox add box-1 tester@vm.example --web-port PORT" {
		t.Fatalf("no free port: %q", got)
	}
}
