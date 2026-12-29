// Package secret holds the one type a credential travels in. A Secret cannot be printed, logged or encoded by accident:
// every formatting verb prints "[redacted]", encoding fails, and the bytes sit behind a pointer. The only ways out are
// Reader (a process's stdin) and Reveal, which only cli/internal/sys may call (the layering guard enforces it): there a
// secret goes to a 0600 file or a child's environment. Nothing can put one in an argument list: Cmd.Args holds strings.
package secret

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
)

type Secret struct {
	p *[]byte
}

const redacted = "[redacted]"

func New(b []byte) Secret {
	c := append([]byte(nil), b...)
	return Secret{p: &c}
}

func FromString(s string) Secret {
	return New([]byte(s))
}

var ErrTooLong = errors.New("secret: input is longer than the limit")

func FromReader(r io.Reader, limit int) (Secret, error) {
	b, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return Secret{}, err
	}
	if len(b) > limit {
		Wipe(b)
		return Secret{}, ErrTooLong
	}
	b = bytes.TrimRight(b, "\r\n")
	s := Secret{p: &b}
	return s, nil
}

// Join is prefix followed by s as a new Secret (an `app_id=N` line before a key); the prefix is not secret.
func Join(prefix string, s Secret) Secret {
	b := make([]byte, 0, len(prefix)+s.Len())
	b = append(b, prefix...)
	b = append(b, s.Reveal()...)
	return Secret{p: &b}
}

func Wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func (s Secret) Len() int {
	if s.p == nil {
		return 0
	}
	return len(*s.p)
}

func (s Secret) IsEmpty() bool { return s.Len() == 0 }

func (s Secret) Reveal() []byte {
	if s.p == nil {
		return nil
	}
	return *s.p
}

// TrimNewlines is s without trailing line ends ("ghp_x\n" is "ghp_x").
func (s Secret) TrimNewlines() Secret { return New(bytes.TrimRight(s.Reveal(), "\r\n")) }

func (s Secret) Reader() io.Reader {
	return bytes.NewReader(s.Reveal())
}

// Scrub returns text with every occurrence of the secret replaced by "***", for a message that may echo it back.
func (s Secret) Scrub(text string) string {
	if s.Len() == 0 {
		return text
	}
	return strings.ReplaceAll(text, string(s.Reveal()), "***")
}

func (s Secret) Destroy() {
	if s.p != nil {
		Wipe(*s.p)
	}
}

func (Secret) String() string { return redacted }

func (Secret) GoString() string { return redacted }

func (Secret) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, redacted)
}

func (Secret) MarshalJSON() ([]byte, error) {
	return nil, errors.New("secret: refusing to encode a secret as JSON")
}

func (Secret) MarshalText() ([]byte, error) {
	return nil, errors.New("secret: refusing to encode a secret as text")
}

func (Secret) LogValue() slog.Value { return slog.StringValue(redacted) }

func LineProblem(b []byte, max int) string {
	switch {
	case len(b) == 0:
		return "the value is empty"
	case len(b) > max:
		return fmt.Sprintf("the value is longer than %d bytes", max)
	}
	for _, c := range b {
		if c < 0x20 || c == 0x7f {
			return "the value holds a control character (a secret is one line of text)"
		}
	}
	if b[0] == ' ' || b[len(b)-1] == ' ' {
		return "the value starts or ends with a space"
	}
	return ""
}

func (s Secret) LineProblem(max int) string { return LineProblem(s.Reveal(), max) }
