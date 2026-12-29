package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// sudo's password, when the box asks for one: typed at this machine's terminal, or one line of a piped standard input.

func (x *Executor) askAndRun(ctx context.Context, s sys.Session, req Request, dest Dest, words []string, finish finisher) (Outcome, error) {
	// A piped stdin carries sudo's password (wins over the terminal; the only way without one), unless it streams data.
	stdinFree := (req.Stdin == nil || req.StdinApart) && s.In != nil
	if stdinFree && pipedStdin(s.In) {
		return x.passwordFromStdin(ctx, s, req, dest, words, finish)
	}
	if pw, ok, err := x.recall(ctx, s, req, dest); err != nil {
		return Outcome{}, err
	} else if ok {
		return x.withPassword(ctx, s, req, dest, words, pw, finish)
	}
	// the secret took stdin: the password cannot follow it, nor come first (passwordless sudo would seal it as the secret)
	secretIn := req.Stdin != nil && !req.StdinApart
	if s.Getenv("ABOX_NON_INTERACTIVE") == "1" {
		if secretIn {
			return Outcome{}, secretOnStdin(req, "prompts are off (ABOX_NON_INTERACTIVE=1)")
		}
		return Outcome{}, fmt.Errorf("sudo on %s needs a password, and prompts are off (ABOX_NON_INTERACTIVE=1). Give the password on standard input, allow passwordless sudo for abox on the box, or unset ABOX_NON_INTERACTIVE", req.Box.Name)
	}
	pw, err := x.typed(ctx, s, req, dest)
	if err != nil {
		switch {
		case errors.Is(err, sys.ErrNoTerminal) && stdinFree:
			return x.passwordFromStdin(ctx, s, req, dest, words, finish)
		case errors.Is(err, sys.ErrNoTerminal) && secretIn:
			return Outcome{}, secretOnStdin(req, "there is no terminal to ask for it")
		case errors.Is(err, sys.ErrNoTerminal):
			return Outcome{}, fmt.Errorf("sudo on %s needs a password, and there is no terminal to ask for it. Run the command from a terminal, give the password on standard input, or allow passwordless sudo for abox on the box", req.Box.Name)
		}
		return Outcome{}, promptFailure(req, err)
	}
	return x.withPassword(ctx, s, req, dest, words, pw, finish)
}

// typed asks at this machine's terminal until the box accepts a password, which is kept for the process and
// remembered by the keeper (a typed password only: one piped in belongs to its script).
func (x *Executor) typed(ctx context.Context, s sys.Session, req Request, dest Dest) (secret.Secret, error) {
	for attempt := 1; attempt <= maxPwAttempts; attempt++ {
		pw, err := s.Prompt.Password(fmt.Sprintf("[sudo] password for %s: ", dest.Target))
		if err != nil {
			return secret.Secret{}, err
		}
		ok, err := x.verify(ctx, s, req, dest, pw)
		if err != nil {
			return secret.Secret{}, err
		}
		if ok {
			if x.keeper != nil {
				if problem := x.keeper.Remember(req.Box, pw); problem != nil {
					x.mu.Lock()
					say := !x.warned
					x.warned = true
					x.mu.Unlock()
					if say {
						fmt.Fprintf(s.Err, "! %v.\n! So the password is not remembered after this command.\n", problem)
					}
				}
			}
			return pw, nil
		}
		fmt.Fprintln(s.Err, "Sorry, try again.")
	}
	return secret.Secret{}, fmt.Errorf("sudo on %s rejected the password %d times", req.Box.Name, maxPwAttempts)
}

// promptFailure words a prompt's end that is not a password.
func promptFailure(req Request, err error) error {
	switch {
	case errors.Is(err, sys.ErrInterrupted):
		return &exitSilent{130}
	case errors.Is(err, sys.ErrNoInput):
		return fmt.Errorf("no password was given for sudo on %s", req.Box.Name)
	}
	return err
}

// recall is the password the keeper remembers for the box, checked on the box first (then kept for the process); one
// the box no longer accepts is forgotten, and the caller asks.
func (x *Executor) recall(ctx context.Context, s sys.Session, req Request, dest Dest) (secret.Secret, bool, error) {
	if x.keeper == nil {
		return secret.Secret{}, false, nil
	}
	pw, ok := x.keeper.Recall(req.Box)
	if !ok {
		return secret.Secret{}, false, nil
	}
	good, err := x.verify(ctx, s, req, dest, pw)
	if err != nil {
		return secret.Secret{}, false, err
	}
	if !good {
		x.keeper.Forget(req.Box)
		fmt.Fprintf(s.Err, "sudo on %s no longer accepts the remembered password.\n", req.Box.Name)
		return secret.Secret{}, false, nil
	}
	return pw, true, nil
}

// forTerminal is the password a terminal session's sudo needs, from this process, the keeper or this machine's
// terminal. False when sudo there needs none, or nothing can be asked here: sudo then asks on the box's terminal.
func (x *Executor) forTerminal(ctx context.Context, s sys.Session, req Request, dest Dest, words []string) (secret.Secret, bool, error) {
	if pw, ok := x.password(req.Box); ok {
		return pw, true, nil
	}
	code, direct, diag, err := x.probe(ctx, s, req, dest, words)
	switch {
	case err != nil:
		return secret.Secret{}, false, err
	case code == 0 || direct:
		return secret.Secret{}, false, nil
	case code != exitNeedsPassword:
		return secret.Secret{}, false, &RemoteError{Code: code, Message: explainFor(s, req.Box, dest, code, diag), NeverRan: true}
	}
	if pw, ok, err := x.recall(ctx, s, req, dest); err != nil || ok {
		return pw, ok, err
	}
	if s.Getenv("ABOX_NON_INTERACTIVE") == "1" {
		return secret.Secret{}, false, nil
	}
	pw, err := x.typed(ctx, s, req, dest)
	if errors.Is(err, sys.ErrNoTerminal) {
		return secret.Secret{}, false, nil
	}
	if err != nil {
		return secret.Secret{}, false, promptFailure(req, err)
	}
	return pw, true, nil
}

// The terminal session's sudo gets the password through a second session of the same connection: that one makes a
// FIFO in a fresh 0700 directory of the box user's runtime directory and writes the password into it (bounded: a
// reader that never comes leaves nothing behind); the terminal session waits for the FIFO, opens it (the writer goes
// on: a sudo with a timestamp that reads nothing never holds it), removes the directory, gives it to `sudo -S -v`, and
// runs sudo in the same terminal session (sudo-rs keeps its timestamp per session; without a timestamp, as with
// timestamp_timeout=0, sudo asks on the terminal). The password is never in a
// file, a variable or a command line. 95: no FIFO came; 97: sudo did not accept it.
const (
	scriptFIFOWrite = `umask 077; d="${XDG_RUNTIME_DIR:-$HOME/.cache}/abox-sudo-$1"; mkdir -p "${d%/*}" && mkdir "$d" && ` +
		`mkfifo "$d/pw" && timeout 10 sh -c 'exec cat > "$1"' sh "$d/pw"; rm -rf "$d"`
	scriptFIFORead = `d="${XDG_RUNTIME_DIR:-$HOME/.cache}/abox-sudo-$1"; shift; i=0; ` +
		`while [ ! -p "$d/pw" ]; do [ $i -ge 50 ] && exit 95; sleep 0.1; i=$((i+1)); done; ` +
		`exec 3<"$d/pw"; rm -rf "$d"; sudo -S -v -p "" <&3 2>/dev/null; r=$?; exec 3<&-; ` +
		`[ $r -eq 0 ] || exit 97; exec sudo "$@"`
	exitNoFIFO = 95
)

func (x *Executor) throughFIFO(ctx context.Context, s sys.Session, req Request, dest Dest, words []string, pw secret.Secret, finish finisher) (Outcome, error) {
	token, err := fifoToken()
	if err != nil {
		return Outcome{}, err
	}
	writer, cancel := context.WithCancel(ctx)
	defer cancel()
	stdin := io.MultiReader(pw.Reader(), strings.NewReader("\n"))
	proc, err := s.Runner.Start(writer, sys.Cmd{Name: sshName(s), Args: sshArgs(dest, req.options(s), false,
		remoteCommand("sh", "-c", scriptFIFOWrite, "sh", token)), Stdin: stdin, Quiet: true})
	if err != nil {
		return Outcome{}, err
	}
	defer func() {
		cancel()
		_, _ = proc.Wait()
	}()
	command := remoteCommand(append(append([]string{"sh", "-c", scriptFIFORead, "sh", token}, req.base()...), words...)...)
	code, out, diag, err := x.attempt(ctx, s, req, dest, true, false, command, req.Stdin)
	switch {
	case err == nil && code == exitNoFIFO:
		return Outcome{}, &RemoteError{Code: code, NeverRan: true, Message: fmt.Sprintf("could not pass sudo's password to the terminal session on %s "+
			"(no FIFO in ${XDG_RUNTIME_DIR:-$HOME/.cache} within 5 s). Try again, or allow passwordless sudo for abox on the box", req.Box.Name)}
	case err == nil && code == exitNeedsPassword:
		return Outcome{}, &RemoteError{Code: code, NeverRan: true, Message: fmt.Sprintf("sudo on %s did not accept the password", req.Box.Name)}
	}
	return finish(code, out, diag, err)
}

func fifoToken() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// secretOnStdin: sudo needs a password and standard input already carries the secret.
func secretOnStdin(req Request, why string) error {
	return fmt.Errorf("sudo on %s needs a password, and %s. Standard input already carries the secret. Give the secret in a "+
		"file or a file descriptor and the password on standard input, for example `printf '%%s\\n' \"$PW\" | abox %s ... --secret-file <(CMD)` "+
		"(bash, where CMD prints the secret). Or run the command from a terminal, or allow passwordless sudo for abox on the box",
		req.Box.Name, why, strings.Join(req.Verb, " "))
}

// passwordFromStdin reads one line of standard input as sudo's password: one try, nobody can retype it.
func (x *Executor) passwordFromStdin(ctx context.Context, s sys.Session, req Request, dest Dest, words []string, finish finisher) (Outcome, error) {
	pw, err := readLine(s.In, 4096)
	if err != nil {
		return Outcome{}, fmt.Errorf("sudo on %s needs a password, and reading it from standard input failed: %w", req.Box.Name, err)
	}
	if pw.IsEmpty() {
		// nothing piped (a script's stdin on /dev/null, a cron job): the remembered password serves, as on a terminal
		if pw, ok, err := x.recall(ctx, s, req, dest); err != nil {
			return Outcome{}, err
		} else if ok {
			return x.withPassword(ctx, s, req, dest, words, pw, finish)
		}
		return Outcome{}, fmt.Errorf("sudo on %s needs a password, and standard input gave none. Pipe the password in, or run the command from a terminal", req.Box.Name)
	}
	ok, err := x.verify(ctx, s, req, dest, pw)
	if err != nil {
		return Outcome{}, err
	}
	if !ok {
		return Outcome{}, fmt.Errorf("sudo on %s rejected the password given on standard input", req.Box.Name)
	}
	return x.withPassword(ctx, s, req, dest, words, pw, finish)
}

// verify checks the password before anything runs (a wrong one would make sudo read data as retries); a good one is
// kept for the process, a bad one destroyed.
func (x *Executor) verify(ctx context.Context, s sys.Session, req Request, dest Dest, pw secret.Secret) (bool, error) {
	stdin := io.MultiReader(pw.Reader(), strings.NewReader("\n"))
	code, _, diag, err := x.attempt(ctx, s, Request{Box: req.Box, Unattended: req.Unattended, Mode: ModePassthrough}, dest, false, true, remoteCommand("sh", "-c", scriptVerify, "sh"),
		stdin)
	switch {
	case err != nil:
		pw.Destroy()
		return false, err
	case code == 0:
		x.keep(req.Box, pw)
		return true, nil
	case code != 1:
		// only sudo's 1 is a wrong password; asking again after ssh's 255 or a missing sudo would retype a good one
		pw.Destroy()
		return false, &RemoteError{Code: code, Message: explainFor(s, req.Box, dest, code, diag), NeverRan: true}
	}
	pw.Destroy()
	return false, nil
}

// pipedStdin: standard input is a pipe or a file, not a terminal.
func pipedStdin(in io.Reader) bool {
	f, ok := in.(*os.File)
	return ok && !term.IsTerminal(int(f.Fd()))
}

// readLine reads up to the first newline byte by byte (nothing after it is consumed), without the line ending.
func readLine(r io.Reader, limit int) (secret.Secret, error) {
	buf := make([]byte, 0, 64)
	defer func() { secret.Wipe(buf) }()
	one := make([]byte, 1)
	for len(buf) <= limit {
		n, err := r.Read(one)
		if n == 1 {
			if one[0] == '\n' {
				break
			}
			buf = append(buf, one[0])
			continue
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return secret.Secret{}, err
		}
	}
	if len(buf) > limit {
		return secret.Secret{}, fmt.Errorf("the line is longer than %d bytes", limit)
	}
	return secret.New(bytes.TrimRight(buf, "\r")), nil
}

func (x *Executor) withPassword(ctx context.Context, s sys.Session, req Request, dest Dest, words []string, pw secret.Secret, finish finisher) (Outcome, error) {
	stdin := io.MultiReader(pw.Reader(), strings.NewReader("\n"))
	if req.Stdin != nil {
		stdin = io.MultiReader(pw.Reader(), strings.NewReader("\n"), req.Stdin)
	}
	command := remoteCommand(append([]string{"sh", "-c", req.scripts().withPw, "sh"}, words...)...)
	return finish(x.attempt(ctx, s, req, dest, false, false, command, stdin))
}
