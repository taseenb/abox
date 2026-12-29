package sudoagent

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/secret"
)

// A socket path must fit sun_path (104 bytes on macOS): t.TempDir() can be too long there, so a short /tmp folder.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "sa")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

type clock struct{ offset atomic.Int64 }

func (c *clock) now() time.Time           { return time.Now().Add(time.Duration(c.offset.Load())) }
func (c *clock) advance(d time.Duration)  { c.offset.Add(int64(d)) }
func ownUID(*net.UnixConn) (int, error)   { return os.Getuid(), nil }
func otherUID(*net.UnixConn) (int, error) { return os.Getuid() + 1, nil }
func pw(s string) secret.Secret           { return secret.FromString(s) }
func revealed(s secret.Secret) string     { return string(s.Reveal()) }
func waitGone(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err, ok := <-done:
		if !ok {
			return nil
		}
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the agent did not end")
	}
	return nil
}

// serve runs an agent on dir with a fast tick; done receives Serve's result.
func serve(t *testing.T, dir string, opts Options) <-chan error {
	t.Helper()
	ready := make(chan struct{})
	done := make(chan error, 1)
	if opts.Tick == 0 {
		opts.Tick = 10 * time.Millisecond
	}
	if opts.PeerUID == nil {
		opts.PeerUID = ownUID
	}
	opts.Ready = func() { close(ready) }
	stop := make(chan struct{})
	opts.Stop = stop
	go func() { done <- Serve(dir, opts); close(done) }()
	t.Cleanup(func() {
		close(stop)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	})
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the agent did not start: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("the agent did not start")
	}
	return done
}

func TestPutGetListForget(t *testing.T) {
	dir := shortDir(t)
	c := &clock{}
	done := serve(t, dir, Options{Now: c.now, Grace: time.Hour})
	a := Agent{Dir: dir}
	if err := a.Put("staging", "me@10.0.0.4", pw("s3cret word"), 48*time.Hour); err != nil {
		t.Fatal(err)
	}
	got, err := a.Get("staging", "me@10.0.0.4")
	if err != nil || revealed(got) != "s3cret word" {
		t.Fatalf("get = %q, %v", revealed(got), err)
	}
	// the same name at another destination is another box: never its password
	if _, err := a.Get("staging", "me@10.0.0.5"); !errors.Is(err, ErrNone) {
		t.Fatalf("another destination: %v", err)
	}
	if _, err := a.Get("other", "me@10.0.0.4"); !errors.Is(err, ErrNone) {
		t.Fatalf("another box: %v", err)
	}
	_ = a.Put("prod", "root@prod", pw("p"), time.Hour)
	list, err := a.List()
	if err != nil || len(list) != 2 || list[0].Box != "prod" || list[1].Box != "staging" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if !list[1].Until.After(c.now().Add(47 * time.Hour)) {
		t.Fatalf("staging's limit = %v", list[1].Until)
	}
	if n, err := a.Forget("staging"); n != 1 || err != nil {
		t.Fatalf("forget staging = %d, %v", n, err)
	}
	if _, err := a.Get("staging", "me@10.0.0.4"); !errors.Is(err, ErrNone) {
		t.Fatalf("after forget: %v", err)
	}
	if n, _ := a.Forget(""); n != 1 {
		t.Fatalf("forget all = %d", n)
	}
	_ = done
}

func TestExpiresAndEndsWhenEmpty(t *testing.T) {
	dir := shortDir(t)
	c := &clock{}
	done := serve(t, dir, Options{Now: c.now, Grace: 50 * time.Millisecond})
	a := Agent{Dir: dir}
	if err := a.Put("box-1", "me@h", pw("x"), 2*time.Hour); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Hour)
	if _, err := a.Get("box-1", "me@h"); err != nil {
		t.Fatalf("within the limit: %v", err)
	}
	c.advance(time.Hour)
	if _, err := a.Get("box-1", "me@h"); !errors.Is(err, ErrNone) {
		t.Fatalf("past the limit: %v", err)
	}
	if err := waitGone(t, done); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, SocketName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the socket stays after the agent ended: %v", err)
	}
	// no agent: nothing remembered, no error
	if _, err := a.Get("box-1", "me@h"); !errors.Is(err, ErrNone) {
		t.Fatalf("no agent: %v", err)
	}
	if n, err := a.Forget(""); n != 0 || err != nil {
		t.Fatalf("no agent forget = %d, %v", n, err)
	}
	if list, err := a.List(); list != nil || err != nil {
		t.Fatalf("no agent list = %v, %v", list, err)
	}
}

func TestEndsAfterTheGraceWhenNothingIsPut(t *testing.T) {
	done := serve(t, shortDir(t), Options{Grace: 30 * time.Millisecond})
	if err := waitGone(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestAnotherUserGetsNothing(t *testing.T) {
	dir := shortDir(t)
	done := serve(t, dir, Options{Grace: 30 * time.Millisecond, PeerUID: otherUID})
	a := Agent{Dir: dir}
	if _, err := a.Get("box-1", "me@h"); err == nil || errors.Is(err, ErrNone) {
		t.Fatalf("a peer of another uid got an answer: %v", err)
	}
	if err := a.Put("box-1", "me@h", pw("x"), time.Hour); err == nil {
		t.Fatal("a peer of another uid could put")
	}
	_ = waitGone(t, done)
}

func TestRefusesBadRequests(t *testing.T) {
	dir := shortDir(t)
	serve(t, dir, Options{Grace: time.Hour})
	a := Agent{Dir: dir}
	for name, put := range map[string]func() error{
		"no password":    func() error { return a.Put("box-1", "me@h", pw(""), time.Hour) },
		"too long":       func() error { return a.Put("box-1", "me@h", pw(strings.Repeat("x", MaxPassword+1)), time.Hour) },
		"no limit":       func() error { return a.Put("box-1", "me@h", pw("x"), 0) },
		"over the limit": func() error { return a.Put("box-1", "me@h", pw("x"), MaxTTL+time.Hour) },
		"no box":         func() error { return a.Put("", "me@h", pw("x"), time.Hour) },
		"no destination": func() error { return a.Put("box-1", "", pw("x"), time.Hour) },
	} {
		if err := put(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	raw := func(line string) string {
		conn, err := net.Dial("unix", a.Socket())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_, _ = conn.Write([]byte(line))
		out, _ := readLine(conn, maxLine)
		return string(out)
	}
	if out := raw("not json\n"); !strings.Contains(out, "not JSON") {
		t.Errorf("not JSON: %q", out)
	}
	if out := raw(`{"op":"dump"}` + "\n"); !strings.Contains(out, "unknown request") {
		t.Errorf("unknown op: %q", out)
	}
	if out := raw(strings.Repeat("x", maxLine+10) + "\n"); out != "" {
		t.Errorf("an oversized line got an answer: %q", out)
	}
	if _, err := a.Get("box-1", "me@h"); !errors.Is(err, ErrNone) {
		t.Fatalf("a refused put was kept: %v", err)
	}
}

func TestOneAgentPerDirectory(t *testing.T) {
	dir := shortDir(t)
	serve(t, dir, Options{Grace: time.Hour})
	if err := Serve(dir, Options{PeerUID: ownUID}); !errors.Is(err, ErrRunning) {
		t.Fatalf("a second agent: %v", err)
	}
}

func TestALeftoverSocketIsReplaced(t *testing.T) {
	dir := shortDir(t)
	ln, err := net.Listen("unix", filepath.Join(dir, SocketName))
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()
	serve(t, dir, Options{Grace: time.Hour})
	a := Agent{Dir: dir}
	if err := a.Put("box-1", "me@h", pw("x"), time.Hour); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(a.Socket())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %v, %v", info.Mode().Perm(), err)
	}
}

func TestRefusesADirectoryOpenToOthers(t *testing.T) {
	dir := shortDir(t)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Serve(dir, Options{PeerUID: ownUID}); err == nil || !strings.Contains(err.Error(), "open to other users") {
		t.Fatalf("Serve = %v", err)
	}
}

// TestHelperAgent is the agent a Put starts in TestPutStartsTheAgent (this test binary, run again).
func TestHelperAgent(t *testing.T) {
	dir := os.Getenv("SUDOAGENT_HELPER_DIR")
	if dir == "" {
		t.Skip("run by TestPutStartsTheAgent")
	}
	if wd, _ := os.Getwd(); wd != "/" { // the first command's folder must not stay in use
		os.Exit(4)
	}
	if err := Serve(dir, Options{Grace: 100 * time.Millisecond, Tick: 10 * time.Millisecond, Harden: true}); err != nil {
		os.Exit(3)
	}
	os.Exit(0)
}

func TestPutStartsTheAgent(t *testing.T) {
	dir := shortDir(t)
	a := Agent{Dir: dir, Exe: os.Args[0], Args: []string{"-test.run=^TestHelperAgent$"},
		Env: append(os.Environ(), "SUDOAGENT_HELPER_DIR="+dir)}
	if err := a.Put("box-1", "me@h", pw("typed once"), time.Hour); err != nil {
		t.Fatal(err)
	}
	got, err := a.Get("box-1", "me@h")
	if err != nil || revealed(got) != "typed once" {
		t.Fatalf("get = %q, %v", revealed(got), err)
	}
	if n, err := a.Forget(""); n != 1 || err != nil {
		t.Fatalf("forget = %d, %v", n, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(a.Socket()); errors.Is(err, os.ErrNotExist) {
			return // emptied: it ended and took its socket with it
		}
		if time.Now().After(deadline) {
			t.Fatal("the started agent did not end once emptied")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// An agent whose socket is removed (a logout empties the runtime directory) can no longer be reached: it ends.
func TestEndsWhenItsSocketIsGone(t *testing.T) {
	dir := shortDir(t)
	done := serve(t, dir, Options{Grace: time.Hour})
	a := Agent{Dir: dir}
	if err := a.Put("box-1", "me@h", pw("x"), time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(a.Socket()); err != nil {
		t.Fatal(err)
	}
	if err := waitGone(t, done); err != nil {
		t.Fatal(err)
	}
}

// A second agent took the path: the first one ends without unlinking the second one's socket.
func TestLeavesASocketThatIsNotItsOwn(t *testing.T) {
	dir := shortDir(t)
	done := serve(t, dir, Options{Grace: time.Hour})
	sock := filepath.Join(dir, SocketName)
	if err := os.Remove(sock); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := waitGone(t, done); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(sock); err != nil {
		t.Fatalf("the other socket was removed: %v", err)
	}
}

// The client sends nothing to a socket in a directory open to others (anyone could listen there).
func TestTheClientRefusesADirectoryOpenToOthers(t *testing.T) {
	dir := shortDir(t)
	ln, err := net.Listen("unix", filepath.Join(dir, SocketName))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan bool, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			_ = c.Close()
		}
		got <- err == nil
	}()
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	err = Agent{Dir: dir}.Put("box-1", "me@h", pw("x"), time.Hour)
	if err == nil || !strings.Contains(err.Error(), "open to other users") {
		t.Fatalf("Put = %v", err)
	}
	if _, err := (Agent{Dir: dir}).Get("box-1", "me@h"); err == nil || errors.Is(err, ErrNone) {
		t.Fatalf("Get = %v", err)
	}
	select {
	case <-got:
		t.Fatal("the client dialed the socket")
	case <-time.After(100 * time.Millisecond):
	}
}

// The limit is kept on the wall clock: the monotonic one stops while the machine sleeps.
func TestTheLimitIsOnTheWallClock(t *testing.T) {
	mem, err := newArena()
	if err != nil {
		t.Fatal(err)
	}
	defer mem.close()
	s := &server{opts: Options{Now: time.Now}, arena: mem, entries: map[string]*entry{}}
	if !strings.Contains(time.Now().String(), "m=") {
		t.Skip("this clock has no monotonic reading")
	}
	s.answer(request{Op: "put", Box: "box-1", Dest: "me@h", Password: []byte("x"), TTL: 60})
	e := s.entries[key("box-1", "me@h")]
	if e == nil || strings.Contains(e.until.String(), "m=") || strings.Contains(s.empty.String(), "m=") {
		t.Fatalf("until = %v", e)
	}
}

// The passwords live in the arena, not in the entries: a slot is written, rewritten in place, wiped when freed, and a
// full arena refuses a new password but still takes a new one for a held slot.
func TestTheArenaStoresOverwritesWipesAndFills(t *testing.T) {
	a, err := newArena()
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	t.Logf("locked: %v", a.locked)
	i, err := a.put(-1, []byte("first-password"))
	if err != nil || string(a.get(i, 14)) != "first-password" {
		t.Fatalf("store: slot %d, %v", i, err)
	}
	if j, err := a.put(i, []byte("second")); err != nil || j != i || string(a.get(i, 6)) != "second" {
		t.Fatalf("overwrite: slot %d, %v", j, err)
	}
	if rest := a.slot(i)[6:14]; string(rest) != string(make([]byte, 8)) {
		t.Fatalf("an overwrite leaves the longer password's tail: %q", rest)
	}
	a.free(i)
	if string(a.slot(i)) != string(make([]byte, MaxPassword)) {
		t.Fatal("a freed slot is not wiped")
	}
	for n := 0; n < arenaSlots; n++ {
		if _, err := a.put(-1, []byte("pw")); err != nil {
			t.Fatalf("slot %d: %v", n, err)
		}
	}
	if _, err := a.put(-1, []byte("one more")); !errors.Is(err, errFull) {
		t.Fatalf("a full arena takes another password: %v", err)
	}
	if _, err := a.put(3, []byte("again")); err != nil {
		t.Fatalf("a full arena refuses a held slot's new password: %v", err)
	}
	if _, err := a.put(-1, make([]byte, MaxPassword+1)); err == nil {
		t.Fatal("a password past MaxPassword fits")
	}
	a.close()
	if a.mem != nil {
		t.Fatal("close keeps the region")
	}
	if _, err := a.put(-1, []byte("late")); err == nil {
		t.Fatal("a closed arena takes a password")
	}
}

// Through the agent: forget and expiry free the slot (it is wiped), and a full agent refuses a new box.
func TestTheAgentKeepsPasswordsInTheArena(t *testing.T) {
	dir := shortDir(t)
	c := &clock{}
	serve(t, dir, Options{Now: c.now, Grace: time.Hour})
	a := Agent{Dir: dir}
	if err := a.Put("box-1", "me@h", pw("hunter2"), time.Hour); err != nil {
		t.Fatal(err)
	}
	for n := 1; n < arenaSlots; n++ {
		if err := a.Put("box"+string(rune('a'+n)), "me@h", pw("x"), time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Put("one-more", "me@h", pw("x"), time.Hour); err == nil || !strings.Contains(err.Error(), "abox lock") {
		t.Fatalf("a full agent takes a new box: %v", err)
	}
	if err := a.Put("box-1", "me@h", pw("hunter3"), time.Hour); err != nil {
		t.Fatalf("a full agent refuses a held box's new password: %v", err)
	}
	if got, err := a.Get("box-1", "me@h"); err != nil || revealed(got) != "hunter3" {
		t.Fatalf("get: %q, %v", revealed(got), err)
	}
	c.advance(2 * time.Minute) // the 15 short ones expire, their slots free again
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := a.Put("one-more", "me@h", pw("y"), time.Hour); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expiry does not free the slots")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n, err := a.Forget("box-1"); err != nil || n != 1 {
		t.Fatalf("forget: %d, %v", n, err)
	}
	if _, err := a.Get("box-1", "me@h"); err == nil {
		t.Fatal("a forgotten password is still there")
	}
}

// A directory open to its group is open to other users too: the agent does not listen there and the client does not dial.
func TestADirectoryOpenToItsGroupIsRefused(t *testing.T) {
	dir := shortDir(t)
	if err := os.Chmod(dir, 0o770); err != nil {
		t.Fatal(err)
	}
	if err := Serve(dir, Options{PeerUID: ownUID, Grace: time.Millisecond, Tick: time.Millisecond}); err == nil || !strings.Contains(err.Error(), "open to other users") {
		t.Fatalf("Serve = %v", err)
	}
	if _, err := (Agent{Dir: dir}).Get("box-1", "me@h"); err == nil || !strings.Contains(err.Error(), "open to other users") {
		t.Fatalf("Get = %v", err)
	}
}

// An agent with no control directory is never started: it could never be reached, and in a test binary the start would
// run the tests again (a mutant made a chain of 142 of them). The Exe here would fail the test if it ran.
func TestNoControlDirectoryStartsNothing(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "started")
	a := Agent{Exe: "/bin/sh", Args: []string{"-c", "touch " + marker}}
	err := a.Put("prod", "u@h:22", secret.FromString("hunter2"), time.Hour)
	if err == nil || !strings.Contains(err.Error(), "no control directory") {
		t.Fatalf("a put with no directory: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("a process was started for an agent with no control directory")
	}
}
