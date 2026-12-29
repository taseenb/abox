package ops

import (
	"encoding/json"
	"reflect"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/secret"
)

// Secret is a request's secret field: a JSON string decoded straight into a secret.Secret, never a Go string (which
// could not be wiped), and never encoded back, so no answer or audit line can carry it.
type Secret struct {
	secret.Secret
	set bool
}

func (s Secret) Given() bool { return s.set }

func (s *Secret) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		*s = Secret{}
		return nil
	}
	b, err := unquote(raw)
	if err != nil {
		return err
	}
	s.Secret = secret.New(b)
	s.set = true
	secret.Wipe(b)
	return nil
}

var errNotString = &json.UnmarshalTypeError{Value: "value", Type: reflect.TypeOf("")}

func unquote(raw []byte) ([]byte, error) {
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return nil, errNotString
	}
	in := raw[1 : len(raw)-1]
	out := make([]byte, 0, len(in))
	for i := 0; i < len(in); i++ {
		c := in[i]
		switch {
		case c == '"' || c < 0x20:
			secret.Wipe(out)
			return nil, errNotString
		case c != '\\':
			out = append(out, c)
			continue
		}
		i++
		if i >= len(in) {
			secret.Wipe(out)
			return nil, errNotString
		}
		switch in[i] {
		case '"', '\\', '/':
			out = append(out, in[i])
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u':
			r, n := hex4(in[i+1:])
			if n == 0 {
				secret.Wipe(out)
				return nil, errNotString
			}
			i += n
			if utf16.IsSurrogate(r) {
				r2, n2 := rune(-1), 0
				if i+2 < len(in) && in[i+1] == '\\' && in[i+2] == 'u' {
					r2, n2 = hex4(in[i+3:])
				}
				if n2 == 0 {
					r = utf8.RuneError
				} else if dec := utf16.DecodeRune(r, r2); dec != utf8.RuneError {
					r = dec
					i += 2 + n2
				} else {
					r = utf8.RuneError
				}
			}
			out = utf8.AppendRune(out, r)
		default:
			secret.Wipe(out)
			return nil, errNotString
		}
	}
	return out, nil
}

func hex4(b []byte) (rune, int) {
	if len(b) < 4 {
		return 0, 0
	}
	var r rune
	for _, c := range b[:4] {
		switch {
		case c >= '0' && c <= '9':
			r = r<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return 0, 0
		}
	}
	return r, 4
}
