// Package sudoagent keeps the sudo passwords of boxes typed at this machine in the memory of one small process of the
// user, for a limit, so that a client asks for a box's password once. The agent listens on a socket only the
// user can open (0600 in the per-user 0700 control directory), answers only a peer of its own uid, keeps the passwords
// in a small locked region outside the Go heap (arena.go), never writes a password anywhere, and exits once it holds
// nothing. Any program running as the user can ask it for a password: sudo needs the password itself, so unlike
// ssh-agent it must hand it out (docs/security.md).
package sudoagent

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"
)

// SocketName is the agent's socket in the per-user control directory (remote.SocketPath's).
const SocketName = "sudo-agent.sock"

// MaxTTL bounds a remembered password's life; MaxPassword its length.
const (
	MaxTTL      = 720 * time.Hour
	MaxPassword = 4096
)

// ErrRunning: another agent already answers on the socket.
var ErrRunning = errors.New("a sudo agent is already running")

type Options struct {
	Now func() time.Time
	// Grace: how long an agent that holds nothing lives (after its start, or after it was emptied).
	Grace time.Duration
	// Tick: how often expiries are checked.
	Tick time.Duration
	// PeerUID reads a connection's peer uid (it must be this process's); nil is the OS's.
	PeerUID func(*net.UnixConn) (int, error)
	// Harden applies the process protections (no core file, no debugger, not dumpable); the command sets it.
	Harden bool
	// Ready is called once the socket listens; Stop ends the agent when closed (tests).
	Ready func()
	Stop  <-chan struct{}
}

// entry: a password's box and limit; the password itself is in the arena's slot, n bytes long.
type entry struct {
	box, dest string
	slot, n   int
	until     time.Time
}

type server struct {
	opts    Options
	uid     int
	mu      sync.Mutex
	arena   *arena
	entries map[string]*entry
	empty   time.Time // when the agent last held nothing
}

func key(box, dest string) string { return box + "\x00" + dest }

// now is the wall clock, not the monotonic one: that one stops while the machine sleeps, and a limit must not.
func (s *server) now() time.Time { return s.opts.Now().Round(0) }

// Serve runs the agent on dir's socket until it holds nothing past the grace, or a signal stops it.
func Serve(dir string, opts Options) error {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Grace <= 0 {
		opts.Grace = 10 * time.Second
	}
	if opts.Tick <= 0 {
		opts.Tick = time.Second
	}
	if opts.PeerUID == nil {
		opts.PeerUID = peerUID
	}
	if opts.Harden {
		harden()
	}
	uid := os.Getuid()
	if err := checkDir(dir, uid); err != nil {
		return err
	}
	path := filepath.Join(dir, SocketName)
	if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
		_ = conn.Close()
		return ErrRunning
	}
	_ = os.Remove(path) // a socket nobody answers on: a leftover of an agent that was killed
	old := syscall.Umask(0o177)
	ln, err := net.Listen("unix", path)
	syscall.Umask(old)
	if err != nil {
		return fmt.Errorf("the sudo agent cannot listen on %s: %w", path, err)
	}
	// Close would unlink the path even when it is another agent's socket now: remove it only while it is this one's
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(path)
		return err
	}
	own, err := os.Lstat(path)
	if err != nil {
		_ = ln.Close()
		return err
	}
	ours := func() bool {
		info, err := os.Lstat(path)
		return err == nil && os.SameFile(own, info)
	}
	end := func() {
		if ours() {
			_ = os.Remove(path)
		}
		_ = ln.Close()
	}
	mem, err := newArena()
	if err != nil {
		end()
		return err
	}
	s := &server{opts: opts, uid: uid, arena: mem, entries: map[string]*entry{}}
	s.empty = s.now()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(stop)
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(opts.Tick)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				end()
				return
			case <-opts.Stop:
				end()
				return
			case <-done:
				return
			case <-ticker.C:
				// a socket removed or replaced (a logout emptied the runtime directory, a second agent took the
				// path): nothing can reach this agent any more, so it forgets everything and ends
				if !ours() {
					_ = ln.Close()
					return
				}
				if s.expire() {
					end()
					return
				}
			}
		}
	}()
	if opts.Ready != nil {
		opts.Ready()
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			break
		}
		go s.handle(conn.(*net.UnixConn))
	}
	close(done)
	s.wipeAll()
	return nil
}

// expire drops the entries past their limit; true when the agent should end (empty past the grace).
func (s *server) expire() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, e := range s.entries {
		if !now.Before(e.until) {
			s.arena.free(e.slot)
			delete(s.entries, k)
			if len(s.entries) == 0 {
				s.empty = now
			}
		}
	}
	return len(s.entries) == 0 && now.Sub(s.empty) >= s.opts.Grace
}

func (s *server) wipeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.entries {
		delete(s.entries, k)
	}
	s.arena.close()
}

func (s *server) handle(conn *net.UnixConn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if uid, err := s.opts.PeerUID(conn); err != nil || uid != s.uid {
		return // another user's process (or one whose uid cannot be read): never a word
	}
	line, err := readLine(conn, maxLine)
	if err != nil {
		return
	}
	req, err := decodeRequest(line)
	wipe(line)
	if err != nil {
		_, _ = conn.Write(encodeError(err.Error()))
		return
	}
	out := s.answer(req)
	wipe(req.Password)
	_, _ = conn.Write(out)
	wipe(out)
}

func (s *server) answer(req request) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	switch req.Op {
	case "put":
		if req.Box == "" || req.Dest == "" {
			return encodeError("put needs a box and its destination")
		}
		if len(req.Password) == 0 || len(req.Password) > MaxPassword {
			return encodeError(fmt.Sprintf("a password must be 1 to %d bytes", MaxPassword))
		}
		ttl := time.Duration(req.TTL) * time.Second
		if ttl <= 0 || ttl > MaxTTL {
			return encodeError(fmt.Sprintf("the time limit must be above 0 and at most %s", MaxTTL))
		}
		k := key(req.Box, req.Dest)
		slot := -1
		if old, ok := s.entries[k]; ok {
			slot = old.slot
		}
		slot, err := s.arena.put(slot, req.Password)
		if err != nil {
			return encodeError(err.Error())
		}
		s.entries[k] = &entry{box: req.Box, dest: req.Dest, slot: slot, n: len(req.Password), until: now.Add(ttl)}
		return encodeOK()
	case "get":
		e, ok := s.entries[key(req.Box, req.Dest)]
		if !ok || !now.Before(e.until) {
			return encodeError(errNone.Error())
		}
		return encodePassword(s.arena.get(e.slot, e.n))
	case "forget":
		n := 0
		for k, e := range s.entries {
			if req.Box == "" || e.box == req.Box {
				s.arena.free(e.slot)
				delete(s.entries, k)
				n++
			}
		}
		if n > 0 && len(s.entries) == 0 {
			s.empty = now
		}
		return encodeForgot(n)
	case "list":
		var list []Entry
		for _, e := range s.entries {
			if now.Before(e.until) {
				list = append(list, Entry{Box: e.box, Dest: e.dest, Until: e.until.UTC()})
			}
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].Box != list[j].Box {
				return list[i].Box < list[j].Box
			}
			return list[i].Dest < list[j].Dest
		})
		return encodeList(list)
	}
	return encodeError(fmt.Sprintf("unknown request %q", req.Op))
}

// checkDir: the directory exists (made 0700 when missing), belongs to uid and is open to nobody else.
func checkDir(dir string, uid int) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return ownDir(dir, uid)
}

// ownDir: dir is a directory (not a link) that belongs to uid and is open to nobody else. The client checks it too
// before it dials: a socket in a directory another user made could be anyone's.
func ownDir(dir string, uid int) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	switch {
	case !info.IsDir():
		return fmt.Errorf("%s is not a directory", dir)
	case !ok || int(st.Uid) != uid:
		return fmt.Errorf("%s does not belong to this user, so the sudo agent is not used there", dir)
	case info.Mode().Perm()&0o077 != 0:
		return fmt.Errorf("%s is open to other users (%04o), so the sudo agent is not used there", dir, info.Mode().Perm())
	}
	return nil
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
