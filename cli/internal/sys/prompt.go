package sys

import (
	"bufio"
	"errors"
	"fmt"
	"github.com/taseenb/abox/cli/internal/testhooks"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/taseenb/abox/cli/internal/secret"
)

type Prompter interface {
	Ask(question string) (string, error)
	Password(question string) (secret.Secret, error)
}

var ErrNoTerminal = errors.New("no terminal to ask on")

var ErrInterrupted = errors.New("interrupted")

var ErrNoInput = errors.New("no answer was given")

// TTYPrompter asks on /dev/tty, so it works when stdin carries data (a tar on stdin needing a sudo password). Opening
// the device is the test (`-r /dev/tty` is true in containers where opening fails).
type TTYPrompter struct {
	Device string
}

func (p TTYPrompter) open() (*os.File, error) {
	device := p.Device
	if device == "" {
		device = "/dev/tty"
	}
	tty, err := os.OpenFile(device, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrNoTerminal, err)
	}
	if !term.IsTerminal(int(tty.Fd())) {
		_ = tty.Close()
		return nil, fmt.Errorf("%w (%s is not a terminal)", ErrNoTerminal, device)
	}
	return tty, nil
}

// Ctrl-C and a stop signal end it with ErrInterrupted, Ctrl-D on an empty line with ErrNoInput (a read blocked on
// the keyboard never sees a cancelled context).
func (p TTYPrompter) Ask(question string) (string, error) {
	tty, err := p.open()
	if err != nil {
		return "", err
	}
	defer tty.Close()
	if _, err := fmt.Fprint(tty, question); err != nil {
		return "", err
	}
	type answer struct {
		line string
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		line, err := bufio.NewReader(tty).ReadString('\n')
		done <- answer{line, err}
	}()
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	select {
	case a := <-done:
		if a.err != nil && a.line == "" {
			if errors.Is(a.err, io.EOF) {
				return "", ErrNoInput
			}
			return "", a.err
		}
		return strings.TrimRight(a.line, "\r\n"), nil
	case <-sigs:
		_, _ = fmt.Fprintln(tty)
		return "", ErrInterrupted
	}
}

// Raw mode: Ctrl-C and Ctrl-D reach readSecretLine as keys (ReadPassword loops on Ctrl-D); a stop signal restores.
func (p TTYPrompter) Password(question string) (secret.Secret, error) {
	tty, err := p.open()
	if err != nil {
		return secret.Secret{}, err
	}
	defer tty.Close()
	if _, err := fmt.Fprint(tty, question); err != nil {
		return secret.Secret{}, err
	}
	fd := int(tty.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		return secret.Secret{}, err
	}
	restore := func() { _ = term.Restore(fd, old) }
	defer restore()
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	type answer struct {
		b   []byte
		err error
	}
	done := make(chan answer, 1)
	go func() {
		b, err := readSecretLine(fdReader(fd))
		done <- answer{b, err}
	}()
	select {
	case a := <-done:
		restore()
		_, _ = fmt.Fprintln(tty)
		if a.err != nil {
			return secret.Secret{}, a.err
		}
		s := secret.New(a.b)
		secret.Wipe(a.b)
		return s, nil
	case <-sigs:
		restore()
		_, _ = fmt.Fprintln(tty)
		return secret.Secret{}, ErrInterrupted
	}
}

type fdReader int

func (r fdReader) Read(p []byte) (int, error) {
	for {
		n, err := syscall.Read(int(r), p)
		if err == syscall.EINTR {
			continue
		}
		if n < 0 {
			n = 0
		}
		if err == nil && n == 0 {
			return 0, io.EOF
		}
		return n, err
	}
}

func readSecretLine(r io.Reader) ([]byte, error) {
	buf := make([]byte, 0, 128)
	var b [1]byte
	for {
		n, err := r.Read(b[:])
		if n == 1 {
			switch c := b[0]; {
			case c == '\r' || c == '\n':
				return buf, nil
			case c == 0x03:
				secret.Wipe(buf)
				return nil, ErrInterrupted
			case c == 0x04:
				if len(buf) == 0 {
					return nil, ErrNoInput
				}
			case c == 0x7f || c == 0x08:
				buf = dropLastCharacter(buf)
			case c == 0x15:
				secret.Wipe(buf)
				buf = buf[:0]
			case c < 0x20:
			default:
				buf = append(buf, c)
			}
			continue
		}
		if err != nil {
			if len(buf) > 0 {
				return buf, nil
			}
			if errors.Is(err, io.EOF) {
				return nil, ErrNoInput
			}
			return nil, err
		}
	}
}

func dropLastCharacter(b []byte) []byte {
	if len(b) == 0 {
		return b
	}
	i := len(b) - 1
	for i > 0 && b[i]&0xC0 == 0x80 {
		i--
	}
	for j := i; j < len(b); j++ {
		b[j] = 0
	}
	return b[:i]
}

// ScriptedPrompter (ABOX_TEST=1 only) answers with ABOX_TEST_PROMPTS's next line, consumed; none is ErrNoTerminal.
type ScriptedPrompter struct {
	Path string
	Err  io.Writer
	FS   FS
}

func (p ScriptedPrompter) next(question string) (string, error) {
	_, _ = fmt.Fprintln(p.Err, question)
	data, err := p.FS.ReadFile(p.Path)
	if err != nil || len(data) == 0 {
		return "", ErrNoTerminal
	}
	line, rest, _ := strings.Cut(string(data), "\n")
	if err := p.FS.WriteFile(p.Path, []byte(rest), 0o600); err != nil {
		return "", err
	}
	return line, nil
}

func (p ScriptedPrompter) Ask(question string) (string, error) { return p.next(question) }

func (p ScriptedPrompter) Password(question string) (secret.Secret, error) {
	answer, err := p.next(question)
	if err != nil {
		return secret.Secret{}, err
	}
	return secret.FromString(answer), nil
}

func (ScriptedPrompter) Available() bool { return true }

func PrompterFromEnv(getenv func(string) string, errOut io.Writer, files FS) Prompter {
	if testhooks.Test(getenv) && testhooks.Getenv(getenv, "ABOX_TEST_PROMPTS") != "" {
		return ScriptedPrompter{Path: testhooks.Getenv(getenv, "ABOX_TEST_PROMPTS"), Err: errOut, FS: files}
	}
	return TTYPrompter{}
}

type Asker interface {
	Available() bool
}

// a /dev/tty that exists but cannot be opened, as in a container, is no terminal
func (p TTYPrompter) Available() bool {
	tty, err := p.open()
	if err != nil {
		return false
	}
	_ = tty.Close()
	return true
}

func PromptAvailable(getenv func(string) string, p Prompter) bool {
	if getenv("ABOX_NON_INTERACTIVE") == "1" {
		return false
	}
	if a, ok := p.(Asker); ok {
		return a.Available()
	}
	return true
}

// Held is p whose questions call hold first and its release after: a spinner stays off the terminal while a prompt
// writes there itself (sudo's password on /dev/tty).
func Held(p Prompter, hold func() (release func())) Prompter { return held{p, hold} }

type held struct {
	p    Prompter
	hold func() func()
}

func (h held) Ask(question string) (string, error) {
	defer h.hold()()
	return h.p.Ask(question)
}

func (h held) Password(question string) (secret.Secret, error) {
	defer h.hold()()
	return h.p.Password(question)
}

// Available is p's own (PromptAvailable).
func (h held) Available() bool {
	if a, ok := h.p.(Asker); ok {
		return a.Available()
	}
	return true
}

type NoPrompt struct{}

func (NoPrompt) Ask(string) (string, error) { return "", ErrNoInput }

func (NoPrompt) Password(string) (secret.Secret, error) { return secret.Secret{}, ErrNoInput }

func (NoPrompt) Available() bool { return false }
