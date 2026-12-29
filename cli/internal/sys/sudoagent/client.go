package sudoagent

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/taseenb/abox/cli/internal/secret"
)

// Agent is the client side: Dir is the per-user control directory; Exe the abox binary that serves (`abox
// sudo-agent --dir DIR`), empty for this one. Every call is bounded; an absent agent is no error.
type Agent struct {
	Dir string
	Exe string
	// Args replace the serving command's arguments (tests run their own binary).
	Args []string
	// Env is the serving process's whole environment; nil keeps a few of this one's (HOME, PATH, TMPDIR, ...).
	Env []string
}

// ErrNone: the agent holds no password for that box (or no agent runs).
var ErrNone = errNone

const callTimeout = 2 * time.Second

func (a Agent) Socket() string { return filepath.Join(a.Dir, SocketName) }

// Get is the password remembered for box at dest, or ErrNone.
func (a Agent) Get(box, dest string) (secret.Secret, error) {
	r, err := a.call(encodeRequest(request{Op: "get", Box: box, Dest: dest}))
	if errors.Is(err, errNoAgent) {
		return secret.Secret{}, ErrNone
	}
	if err != nil {
		return secret.Secret{}, err
	}
	defer wipe(r.Password)
	if !r.OK {
		if r.Error == errNone.Error() {
			return secret.Secret{}, ErrNone
		}
		return secret.Secret{}, errors.New(r.Error)
	}
	return secret.New(r.Password), nil
}

// Put remembers pw for box at dest for ttl, starting the agent when none runs.
func (a Agent) Put(box, dest string, pw secret.Secret, ttl time.Duration) error {
	line := encodePut(box, dest, pw.Reveal(), ttl)
	defer wipe(line)
	r, err := a.call(line)
	if errors.Is(err, errNoAgent) {
		if err = a.start(); err != nil {
			return err
		}
		r, err = a.call(line)
	}
	if err != nil {
		return err
	}
	if !r.OK {
		return errors.New(r.Error)
	}
	return nil
}

// Forget drops box's passwords (every box's when box is empty); the count forgotten.
func (a Agent) Forget(box string) (int, error) {
	r, err := a.call(encodeRequest(request{Op: "forget", Box: box}))
	if errors.Is(err, errNoAgent) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !r.OK {
		return 0, errors.New(r.Error)
	}
	return r.Forgot, nil
}

// List is what is remembered (boxes and limits, never a password); nil when no agent runs.
func (a Agent) List() ([]Entry, error) {
	r, err := a.call(encodeRequest(request{Op: "list"}))
	if errors.Is(err, errNoAgent) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !r.OK {
		return nil, errors.New(r.Error)
	}
	return r.Entries, nil
}

var errNoAgent = errors.New("no sudo agent is running")

func (a Agent) call(line []byte) (reply, error) {
	if a.Dir == "" {
		return reply{}, errNoAgent
	}
	if err := ownDir(a.Dir, os.Getuid()); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return reply{}, errNoAgent
		}
		return reply{}, err
	}
	conn, err := net.DialTimeout("unix", a.Socket(), callTimeout)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
			return reply{}, errNoAgent
		}
		return reply{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(callTimeout))
	if _, err := conn.Write(line); err != nil {
		return reply{}, err
	}
	out, err := readLine(conn, maxLine)
	if err != nil {
		return reply{}, fmt.Errorf("the sudo agent did not answer: %w", err)
	}
	defer wipe(out)
	return decodeReply(out)
}

// start runs the agent in a session of its own (no terminal, no parent to wait for it) and waits for its socket.
func (a Agent) start() error {
	if a.Dir == "" {
		// no control directory: an agent there could never be reached (and a test binary would run its tests again)
		return errors.New("cannot start the sudo agent: there is no control directory")
	}
	exe := a.Exe
	if exe == "" {
		self, err := os.Executable()
		if err != nil {
			return err
		}
		exe = self
	}
	args := a.Args
	if args == nil {
		args = []string{"sudo-agent", "--dir", a.Dir}
	}
	cmd := exec.Command(exe, args...)
	cmd.Env = a.Env
	if cmd.Env == nil {
		for _, k := range []string{"HOME", "USER", "LOGNAME", "PATH", "TMPDIR", "XDG_RUNTIME_DIR"} {
			if v, ok := os.LookupEnv(k); ok {
				cmd.Env = append(cmd.Env, k+"="+v)
			}
		}
	}
	cmd.Dir = "/" // the first command's folder would stay in use (a disk that cannot be ejected) for the agent's life
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot start the sudo agent: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if conn, err := net.DialTimeout("unix", a.Socket(), 200*time.Millisecond); err == nil {
			_ = conn.Close()
			return nil
		}
		select {
		case err := <-exited:
			if err == nil {
				// it found another agent already answering (ErrRunning): use that one
				return nil
			}
			return fmt.Errorf("the sudo agent stopped while it was starting: %w", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	return errors.New("the sudo agent did not start within 2 s")
}
