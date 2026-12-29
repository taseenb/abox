// Package sys is the one place the CLI touches the machine, each part behind an interface with a real and a fake.
package sys

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/taseenb/abox/cli/internal/secret"
)

// GitNoFetch: the environment of a git command that only reads a folder abox did not make. git may fetch an object that
// is missing there, over a transport that the folder's configuration names, which can be any program. An allow list with
// no real protocol in it wins over that configuration; -c protocol.allow=never does not.
var GitNoFetch = []string{"GIT_ALLOW_PROTOCOL=none", "GIT_NO_LAZY_FETCH=1"}

type Cmd struct {
	// Name is looked up on PATH (the child's when Env sets one), never made absolute: tests put stubs first on PATH.
	Name string
	Args []string
	Dir  string

	Env []string
	// SecretEnv is the only way for a secret to get into the child's environment; it implies CleanEnv.
	SecretEnv map[string]secret.Secret
	CleanEnv  bool
	EmptyEnv  bool
	// KeepEnv lets a SecretEnv child inherit the whole environment: only for `abox probe`'s children (systemd-built).
	KeepEnv bool
	Unset   []string

	ExtraFiles []*os.File

	Stdin          io.Reader
	Stdout, Stderr io.Writer

	// Quiet sends output to the null device, for a command that forks into the background and would hold our pipe.
	Quiet bool

	// Timeout bounds the command; zero is TimeoutCaptured for a captured one, none for one given a writer or stdin.
	Timeout time.Duration
	// NewProcessGroup signals the whole group; leave it off for anything that needs the terminal (ssh -t).
	NewProcessGroup bool
	// NewSession: setsid, no controlling terminal, so non-root code cannot reach ours (TIOCSTI); excludes NewProcessGroup.
	NewSession bool
}

var CleanEnvKeys = []string{
	"PATH", "HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "LC_CTYPE", "TERM", "TZ", "TMPDIR",
	"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "SUDO_USER",
}

type Result struct {
	ExitCode       int
	Signal         string
	Stdout, Stderr []byte
	// Cut: a captured output passed CaptureLimit and its end was dropped (Run's error is ErrOutputCut).
	Cut bool
}

func SignalExit(name string) int {
	switch name {
	case "hangup":
		return 129
	case "interrupt":
		return 130
	case "quit":
		return 131
	case "killed":
		return 137
	case "terminated":
		return 143
	}
	return 255
}

func (r Result) OK() bool { return r.ExitCode == 0 && r.Signal == "" }

type Process interface {
	Pid() int
	Signal(sig os.Signal) error
	Wait() (Result, error)
}

type Runner interface {
	// The error is non-nil only when the process could not run to completion or its captured output was cut.
	Run(ctx context.Context, c Cmd) (Result, error)
	Start(ctx context.Context, c Cmd) (Process, error)
}

var ErrNotFound = errors.New("not found on PATH")

// StopAfter is a Runner whose commands run to their end whatever the caller's context, and that starts no new command
// once Stop is done: apt, dpkg or npm are never killed half way.
type StopAfter struct {
	Runner
	Stop context.Context
}

func (r StopAfter) Run(ctx context.Context, c Cmd) (Result, error) {
	if r.Stop.Err() != nil {
		return Result{}, ErrInterrupted
	}
	return r.Runner.Run(ctx, c)
}

func (r StopAfter) Start(ctx context.Context, c Cmd) (Process, error) {
	if r.Stop.Err() != nil {
		return nil, ErrInterrupted
	}
	return r.Runner.Start(ctx, c)
}

// PastStop: r without its StopAfter, for what must still run once Stop is done.
func PastStop(r Runner) Runner {
	if s, ok := r.(StopAfter); ok {
		return PastStop(s.Runner)
	}
	return r
}

func (c Cmd) Describe() string {
	out := c.Name
	for _, a := range c.Args {
		out += " " + a
	}
	return out
}
