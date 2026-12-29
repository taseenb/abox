//go:build unix

package sys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const killGrace = 3 * time.Second

const waitDelay = 2 * time.Second

type OSRunner struct{}

// The default bound and the output cap, variables for the tests alone.
var (
	capturedBound = TimeoutCaptured
	captureLimit  = CaptureLimit
)

// captured: no stdin, no writer, not Quiet: nothing interactive or streaming, so a default bound fits.
func captured(c Cmd) bool { return c.Stdin == nil && c.Stdout == nil && c.Stderr == nil && !c.Quiet }

func (OSRunner) Run(ctx context.Context, c Cmd) (Result, error) {
	p, err := OSRunner{}.Start(ctx, c)
	if err != nil {
		return Result{}, err
	}
	return p.Wait()
}

func (OSRunner) Start(ctx context.Context, c Cmd) (Process, error) {
	env, err := buildEnv(c)
	if err != nil {
		return nil, err
	}
	path, err := lookPath(c.Name, env)
	if err != nil {
		return nil, fmt.Errorf("cannot run %s: %w", c.Name, err)
	}
	var cancel context.CancelFunc
	if c.Timeout == 0 && captured(c) {
		c.Timeout = capturedBound
	}
	if c.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	p, err := startProcess(ctx, cancel, path, c, env)
	if err != nil {
		cancel()
		return nil, err
	}
	return p, nil
}

type osProcess struct {
	cmd      *exec.Cmd
	group    bool
	ctx      context.Context
	cancel   context.CancelFunc
	out, err *capBuffer
	name     string
	stopped  chan struct{}
}

func startProcess(ctx context.Context, cancel context.CancelFunc, path string, c Cmd, env []string) (*osProcess, error) {
	cmd := exec.Command(path, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = env
	cmd.Stdin = c.Stdin
	cmd.ExtraFiles = c.ExtraFiles
	cmd.WaitDelay = waitDelay
	if c.NewSession && c.NewProcessGroup {
		return nil, fmt.Errorf("cannot run %s: NewSession and NewProcessGroup are one choice", c.Name)
	}
	p := &osProcess{cmd: cmd, group: c.NewProcessGroup || c.NewSession, ctx: ctx, cancel: cancel, name: c.Name, stopped: make(chan struct{})}
	switch {
	case c.Quiet:
	case c.Stdout != nil:
		cmd.Stdout = c.Stdout
	default:
		p.out = &capBuffer{limit: captureLimit}
		cmd.Stdout = p.out
	}
	switch {
	case c.Quiet:
	case c.Stderr != nil:
		cmd.Stderr = c.Stderr
	default:
		p.err = &capBuffer{limit: captureLimit}
		cmd.Stderr = p.err
	}
	switch {
	case c.NewSession:
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	case c.NewProcessGroup:
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("cannot start %s: %w", c.Name, err)
	}
	go p.watch()
	return p, nil
}

func (p *osProcess) watch() {
	select {
	case <-p.stopped:
		return
	case <-p.ctx.Done():
	}
	_ = p.Signal(syscall.SIGTERM)
	select {
	case <-p.stopped:
	case <-time.After(killGrace):
		_ = p.Signal(syscall.SIGKILL)
	}
}

func (p *osProcess) Pid() int { return p.cmd.Process.Pid }

func (p *osProcess) Signal(sig os.Signal) error {
	s, ok := sig.(syscall.Signal)
	if p.group && ok {
		return syscall.Kill(-p.cmd.Process.Pid, s)
	}
	return p.cmd.Process.Signal(sig)
}

func (p *osProcess) Wait() (Result, error) {
	waitErr := p.cmd.Wait()
	ctxErr := p.ctx.Err() // before our own cancel: only a timeout or the caller's cancellation counts
	close(p.stopped)
	p.cancel()
	res := Result{}
	if p.out != nil {
		res.Stdout, res.Cut = p.out.Bytes(), p.out.cut
	}
	if p.err != nil {
		res.Stderr, res.Cut = p.err.Bytes(), res.Cut || p.err.cut
	}
	var exit *exec.ExitError
	switch {
	case waitErr == nil:
	case errors.Is(waitErr, exec.ErrWaitDelay):
	case errors.As(waitErr, &exit):
		res.ExitCode = exit.ExitCode()
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			res.Signal = status.Signal().String()
		}
	default:
		return res, fmt.Errorf("%s: %w", p.name, waitErr)
	}
	if ctxErr != nil && !res.OK() {
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			return res, fmt.Errorf("%s: stopped because it ran too long: %w", p.name, ctxErr)
		}
		return res, fmt.Errorf("%s: stopped: %w", p.name, ctxErr)
	}
	if res.Cut {
		return res, fmt.Errorf("%s: %w", p.name, ErrOutputCut)
	}
	return res, nil
}

// ErrOutputCut: a captured command wrote more than CaptureLimit on stdout or stderr; the rest was dropped.
var ErrOutputCut = fmt.Errorf("its output passed %d MiB and was cut", CaptureLimit>>20)

// capBuffer keeps the first limit bytes, never failing a write; a field, not embedded (ReadFrom would bypass Write).
type capBuffer struct {
	buf   bytes.Buffer
	limit int
	cut   bool
}

func (b *capBuffer) Write(data []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room < len(data) {
		b.cut = true
		_, _ = b.buf.Write(data[:max(room, 0)])
		return len(data), nil
	}
	return b.buf.Write(data)
}

func (b *capBuffer) Bytes() []byte { return b.buf.Bytes() }

// An Env entry that is not KEY=VALUE refuses the command; the message names its place, not its text.
func buildEnv(c Cmd) ([]string, error) {
	for i, pair := range c.Env {
		if k, _, ok := strings.Cut(pair, "="); !ok || k == "" {
			return nil, fmt.Errorf("cannot run %s: environment entry %d is not KEY=VALUE", c.Name, i+1)
		}
	}
	for key := range c.SecretEnv {
		if key == "" || strings.Contains(key, "=") {
			return nil, fmt.Errorf("cannot run %s: a secret environment variable has no valid name", c.Name)
		}
	}
	var base []string
	if c.EmptyEnv {
	} else if c.CleanEnv || (len(c.SecretEnv) > 0 && !c.KeepEnv) {
		for _, key := range CleanEnvKeys {
			if v, ok := os.LookupEnv(key); ok {
				base = append(base, key+"="+v)
			}
		}
	} else {
		base = os.Environ()
	}
	env := make([]string, 0, len(base))
	for _, pair := range base {
		key, _, _ := strings.Cut(pair, "=")
		unset := false
		for _, name := range c.Unset {
			unset = unset || key == name
		}
		if !unset {
			env = append(env, pair)
		}
	}
	set := func(pair string) {
		key := pair[:strings.IndexByte(pair+"=", '=')]
		for i, existing := range env {
			if strings.HasPrefix(existing, key+"=") {
				env[i] = pair
				return
			}
		}
		env = append(env, pair)
	}
	for _, pair := range c.Env {
		set(pair)
	}
	for key, value := range c.SecretEnv {
		set(key + "=" + string(value.Reveal()))
	}
	return env, nil
}

func LookPath(name, path string) (string, error) {
	return lookPath(name, []string{"PATH=" + path})
}

func lookPath(name string, env []string) (string, error) {
	if strings.Contains(name, "/") {
		if executable(name) {
			return name, nil
		}
		return "", fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	pathVar := ""
	for _, pair := range env {
		if v, ok := strings.CutPrefix(pair, "PATH="); ok {
			pathVar = v
		}
	}
	for _, dir := range filepath.SplitList(pathVar) {
		if dir == "" {
			dir = "."
		}
		if candidate := filepath.Join(dir, name); executable(candidate) {
			return candidate, nil
		}
	}
	return "", ErrNotFound
}

func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0
}
