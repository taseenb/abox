package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

type Mode int

const (
	ModeDecode Mode = iota + 1
	ModePassthrough
	ModeInteractive
	// ModeCapture is ModeDecode without --json: a Program (not abox), or a verb that prints its own text (config show).
	ModeCapture
)

type Request struct {
	Box Box
	// From is the command on this machine the request runs for (cli.Env): its options go before the verb (Global) and
	// the box's answer is shown in its session (Client.Exec). Every request for an abox verb names it.
	From Origin
	// Global: options before the verb (`abox -v VERB`), which every command takes and the box reads first
	Global []string
	Verb   []string // the command's path words: {"web", "enable"}
	Args   []string
	Mode   Mode
	Root   bool
	// Program runs in place of `abox` (Verb unused), e.g. an installer before abox exists.
	Program []string
	Stdin   io.Reader
	// NoTerminal: no client terminal: an interactive request runs without ssh -t, sudo's password on stdin.
	NoTerminal bool
	// StdinApart: Stdin is not the client's standard input, so that input may still carry sudo's password.
	StdinApart bool
	// Unattended: ssh asks for nothing either (a passphrase, a new host key): nobody waits for this request.
	Unattended bool
}

type Outcome struct {
	Stdout []byte
}

// Sudo passwords are kept in memory only, per box and destination (keptFor), for the process: never written or put on a command line. A keeper
// (the sudo agent) remembers one typed here past the process.
type Executor struct {
	mu        sync.Mutex // `abox web` asks several boxes at once
	passwords map[Box]secret.Secret
	keeper    Keeper
	warned    bool // the keeper's limit problem was said
}

// keptFor: a box's password goes to the destination it was typed for and to no other box that takes the same name.
func keptFor(box Box) Box { return Box{Name: box.Name, Dest: box.Dest} }

func (x *Executor) password(box Box) (secret.Secret, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	pw, ok := x.passwords[keptFor(box)]
	return pw, ok
}

func (x *Executor) keep(box Box, pw secret.Secret) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.passwords == nil {
		x.passwords = map[Box]secret.Secret{}
	}
	x.passwords[keptFor(box)] = pw
}

// drop forgets the password of one box, by its name, in this process and in the keeper: the box no longer accepts it.
func (x *Executor) drop(box Box) {
	x.mu.Lock()
	for kept, pw := range x.passwords {
		if kept.Name == box.Name {
			pw.Destroy()
			delete(x.passwords, kept)
		}
	}
	x.mu.Unlock()
	if x.keeper != nil {
		x.keeper.Forget(box)
	}
}

const (
	// exitCancelled: a command left with Esc or Ctrl-C, or stopped by an interrupt
	exitCancelled     = 130
	exitNoSudo        = 96
	exitNeedsPassword = 97
	exitAskListing    = 98
)

// The login shell on the box may be anything (bash, zsh, fish), so each word is single-quoted and a fixed `sh -c`
// script takes them as "$@". The probe runs nothing: `sudo -n true`, or `sudo -n -ll CMD`, which prints the sudoers
// entry that matches CMD's exact words (the last one, as sudo picks it) with `Options: !authenticate` when it needs no
// password. `sudo -l` alone cannot tell "allowed" from "allowed without a password" once any NOPASSWD rule exists. A
// sudo that prints only the resolved command (sudo-rs, C sudo 1.9.9) makes the probe print it and the whole listing,
// which the client reads (sudolist.go).
//
// The password script keeps one invariant under every sudoers shape: the command reads exactly what follows the
// password line. The box's shell reads that line itself, hands it to `sudo -v` (which validates it and records the
// timestamp, or reads nothing when no password is needed), then runs `sudo -n`, which never reads stdin. Not `exec`:
// without a terminal the timestamp belongs to sudo's parent, the shell. Under `timestamp_timeout=0` no timestamp is
// kept, so a command that needs the password fails ("a password is required"): sudo never got the line, nothing leaks.
const (
	scriptVerify  = `exec sudo -S -p "" -v`
	maxPwAttempts = 3
	maxDecodeSize = 8 << 20
)

func sudoScriptsFor(cmd string) sudoScripts {
	// sudo's long entry for the command decides; a short form (sudo-rs, sudo 1.9.9) exits 98 printing the listing
	head := func(undecided string) string {
		return `command -v sudo >/dev/null 2>&1 || exit 96; if ! sudo -n true 2>/dev/null; then ` +
			`l=$(LC_ALL=C sudo -n -ll ` + cmd + ` 2>/dev/null </dev/null) || exit 97; ` +
			`if printf '%s\n' "$l" | grep -q '^[[:space:]]*Options:.*!authenticate'; then :; ` +
			`elif printf '%s\n' "$l" | grep -q '^[[:space:]]*Options:\|^Sudoers entry'; then exit 97; ` +
			`else ` + undecided + `; fi; fi`
	}
	return sudoScripts{
		probe:  head(`printf '%s\n` + sudoListMarker + `\n' "$l"; LC_ALL=C sudo -n -ll 2>/dev/null </dev/null; exit 98`),
		root:   head(`exit 98`) + `; exec sudo -n ` + cmd,
		run:    `exec sudo -n ` + cmd,
		withPw: `IFS= read -r pw; printf '%s\n' "$pw" | sudo -v -S -p "" 2>/dev/null; unset pw; sudo -n -- ` + cmd + `; exit`,
	}
}

var (
	aboxScripts    = sudoScriptsFor(`abox "$@"`)
	programScripts = sudoScriptsFor(`"$@"`) // a rule allowing only abox does not count for a program
)

type sudoScripts struct{ probe, root, run, withPw string }

func (r Request) scripts() sudoScripts {
	if r.Program != nil {
		return programScripts
	}
	return aboxScripts
}

func (r Request) words() []string {
	if r.Program != nil {
		return append(append([]string{}, r.Program...), r.Args...)
	}
	w := append(append(append([]string{}, r.Global...), r.Verb...), r.Args...)
	if r.Mode == ModeDecode && !slices.Contains(r.Args, "--json") {
		w = append(w, "--json")
	}
	return w
}

func (r Request) base() []string {
	if r.Program != nil {
		return nil
	}
	return []string{"abox"}
}

func quote(word string) string {
	if word != "" && strings.Trim(word, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./:=@+-,") == "" {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

func remoteCommand(words ...string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = quote(w)
	}
	return strings.Join(quoted, " ")
}

func sshName(s sys.Session) string {
	if name := s.Getenv("ABOX_SSH"); name != "" {
		return name
	}
	return "ssh"
}

func sshArgs(dest Dest, mux []string, tty bool, command string) []string {
	args := []string{"-o", "ConnectTimeout=15", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3"}
	args = append(args, mux...)
	if tty {
		// ssh's courtesy lines ("Connection to X closed.") are noise on the box's own terminal; failures stay visible
		args = append(args, "-o", "LogLevel=ERROR", "-t")
	} else {
		args = append(args, "-T")
	}
	args = append(args, dest.Args()...)
	return append(args, command)
}

func (req Request) options(s sys.Session) []string {
	if req.Unattended {
		return append([]string{"-o", "BatchMode=yes"}, muxOptions(s, req.Box)...)
	}
	return muxOptions(s, req.Box)
}

type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 4096 {
		t.b = t.b[len(t.b)-4096:]
	}
	return len(p), nil
}

// lfWriter drops the CR of CR LF: the terminal-safe writer would turn it into a "?".
type lfWriter struct {
	w         io.Writer
	pendingCR bool
}

func (l *lfWriter) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p)+1)
	for _, b := range p {
		if l.pendingCR {
			l.pendingCR = false
			if b != '\n' {
				out = append(out, '\r') // a lone CR stays, for the safe writer to deal with
			}
		}
		if b == '\r' {
			l.pendingCR = true
			continue
		}
		out = append(out, b)
	}
	if len(out) > 0 {
		if _, err := l.w.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

type capped struct {
	buf   bytes.Buffer
	limit int
}

var errTooBig = errors.New("the box's answer is larger than this client accepts")

func (c *capped) Write(p []byte) (int, error) {
	if c.buf.Len()+len(p) > c.limit {
		return 0, errTooBig
	}
	return c.buf.Write(p)
}

func (x *Executor) attempt(ctx context.Context, s sys.Session, req Request, dest Dest, tty, quiet bool, command string, stdin io.Reader) (code int, stdout []byte, errTail string, err error) {
	var diag tail
	var stderr io.Writer = &diag
	if !quiet {
		stderr = io.MultiWriter(&lfWriter{w: s.Err}, &diag)
	}
	c := sys.Cmd{Name: sshName(s), Args: sshArgs(dest, req.options(s), tty, command), Stdin: stdin, Stderr: stderr}
	var captured *capped
	switch {
	case tty:
		c.Stdin, c.Stdout, c.Stderr = s.In, s.TermOut, s.TermErr
	case req.Mode == ModeDecode || req.Mode == ModeCapture:
		captured = &capped{limit: maxDecodeSize}
		c.Stdout = captured
	default:
		c.Stdout = s.Out
	}
	res, runErr := s.Runner.Run(ctx, c)
	if captured != nil {
		stdout = captured.buf.Bytes()
	}
	if runErr != nil {
		if errors.Is(runErr, context.Canceled) {
			return 130, stdout, string(diag.b), &exitSilent{130}
		}
		return 0, stdout, string(diag.b), runErr
	}
	if res.Signal != "" && res.ExitCode == -1 {
		if res.Signal == "interrupt" {
			return 130, stdout, string(diag.b), &exitSilent{130}
		}
		return sys.SignalExit(res.Signal), stdout, string(diag.b), nil
	}
	return res.ExitCode, stdout, string(diag.b), nil
}

type exitSilent struct{ code int }

func (e *exitSilent) Error() string { return "" }

func (e *exitSilent) ExitCode() int { return e.code }

func ExitCodeOf(err error) (int, bool) {
	var coded interface{ ExitCode() int }
	if errors.As(err, &coded) {
		return coded.ExitCode(), true
	}
	return 0, false
}

type RemoteError struct {
	Code    int
	Message string
	// NeverRan: ssh, sudo's probe or the password check failed before the command started (false in a terminal).
	NeverRan bool
	// Stdout is kept on failure: `doctor --json` exits 1 when a check fails.
	Stdout []byte
	// Shown: the command ran and printed its own error here, so Message adds nothing (the client exits with Code only).
	Shown bool
}

func (e *RemoteError) Error() string { return e.Message }

func (e *RemoteError) ExitCode() int { return e.Code }

var connectFailures = []string{
	"ssh: connect to host", "ssh: Could not resolve hostname", "Permission denied (", "Host key verification failed",
	"REMOTE HOST IDENTIFICATION HAS CHANGED", "Too many authentication failures",
}

func connectFailure(diag string) bool {
	for _, words := range connectFailures {
		if strings.Contains(diag, words) {
			return true
		}
	}
	return false
}

func (x *Executor) Exec(ctx context.Context, s sys.Session, req Request) (Outcome, error) {
	dest, err := ParseDest(req.Box.Dest)
	if err != nil {
		return Outcome{}, fmt.Errorf("box %s: %w", req.Box.Name, err)
	}
	if req.Mode == ModeInteractive && req.NoTerminal {
		req.Mode = ModePassthrough
	}
	words := req.words()
	scripts := req.scripts()
	interactive := req.Mode == ModeInteractive

	finish := func(code int, out []byte, diag string, err error) (Outcome, error) {
		switch {
		case err != nil:
			return Outcome{}, err
		case code == 0:
			return Outcome{Stdout: out}, nil
		case code == exitCancelled:
			return Outcome{}, &exitSilent{exitCancelled} // the box's own cancel: it said so ("abox: cancelled")
		}
		neverRan := code == 255 && connectFailure(diag)
		// the box's abox ran and its own error is on this terminal (a terminal session, or its stderr relayed): the
		// generic "the command failed" line would only repeat it
		shown := !neverRan && !explained(code, diag) && (interactive || strings.TrimSpace(diag) != "")
		return Outcome{}, &RemoteError{Code: code, Message: explainFor(s, req.Box, dest, code, diag), NeverRan: neverRan, Shown: shown,
			Stdout: out}
	}

	if !req.Root {
		return finish(x.attempt(ctx, s, req, dest, interactive, false, remoteCommand(append(req.base(), words...)...), req.Stdin))
	}
	if interactive {
		for try := 1; ; try++ {
			pw, ok, err := x.forTerminal(ctx, s, req, dest, words)
			if err != nil {
				return Outcome{}, err
			}
			if !ok {
				// sudo needs no password, or none can be asked here: sudo asks on the box's terminal, if at all
				return finish(x.attempt(ctx, s, req, dest, true, false, remoteCommand(append(append([]string{"sudo"}, req.base()...), words...)...), req.Stdin))
			}
			out, err := x.throughFIFO(ctx, s, req, dest, words, pw, finish)
			if code, _ := ExitCodeOf(err); code == exitNeedsPassword && try == 1 {
				// the box stopped accepting it between the check and the session (nothing ran): ask again, once
				x.drop(req.Box)
				fmt.Fprintf(s.Err, "sudo on %s did not accept the password. Type it again.\n", req.Box.Name)
				continue
			}
			return out, err
		}
	}

	if pw, ok := x.password(req.Box); ok {
		return x.withPassword(ctx, s, req, dest, words, pw, finish)
	}
	run := func(script string) string {
		return remoteCommand(append([]string{"sh", "-c", script, "sh"}, words...)...)
	}
	if req.Stdin != nil {
		// Data must not go down a connection that may fail first (ssh would consume part of it): ask sudo first.
		code, direct, diag, err := x.probe(ctx, s, req, dest, words)
		if err != nil {
			return Outcome{}, err
		}
		switch {
		case code == exitNeedsPassword:
			return x.askAndRun(ctx, s, req, dest, words, finish)
		case code != 0:
			return Outcome{}, &RemoteError{Code: code, Message: explainFor(s, req.Box, dest, code, diag), NeverRan: true}
		case direct:
			return finish(x.attempt(ctx, s, req, dest, false, false, run(scripts.run), req.Stdin))
		}
		return finish(x.attempt(ctx, s, req, dest, false, false, run(scripts.root), req.Stdin))
	}
	code, out, diag, err := x.attempt(ctx, s, req, dest, false, false, run(scripts.root), nil)
	if err == nil && code == exitAskListing {
		if code, _, diag, err = x.probe(ctx, s, req, dest, words); err != nil {
			return Outcome{}, err
		}
		if code == 0 {
			return finish(x.attempt(ctx, s, req, dest, false, false, run(scripts.run), nil))
		}
	}
	if err == nil && code == exitNeedsPassword {
		return x.askAndRun(ctx, s, req, dest, words, finish)
	}
	return finish(code, out, diag, err)
}

type finisher = func(code int, out []byte, diag string, err error) (Outcome, error)

// Stream: a ctx cancel returns nil; a deadline returns its error, so a cut-short snapshot does not look whole.
func (x *Executor) Stream(ctx context.Context, s sys.Session, req Request, sink io.Writer) error {
	req.Mode = ModePassthrough
	s.Out = sink
	_, err := x.Exec(ctx, s, req)
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return ctx.Err()
		}
		return nil
	}
	return err
}
