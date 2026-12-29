package render

import (
	"bytes"
	"io"
	"sync"
)

// SafeWriter makes text terminal-safe, bytewise so valid UTF-8 passes untouched: C0 controls except tab and newline (CR
// and ESC cannot rewrite the screen), DEL, NUL and the UTF-8 form of a C1 control become "?" (some terminals take C1
// for escape introducers). A C2 at the end of a Write is held until the next byte shows whether it starts a C1 pair;
// Flush releases it.
type SafeWriter struct {
	mu        sync.Mutex
	w         io.Writer
	pendingC2 bool
}

func NewSafeWriter(w io.Writer) *SafeWriter {
	return &SafeWriter{w: w}
}

func (s *SafeWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]byte, 0, len(p)+1)
	for _, b := range p {
		if s.pendingC2 {
			s.pendingC2 = false
			if b >= 0x80 && b <= 0x9f {
				out = append(out, '?')
				continue
			}
			out = append(out, 0xc2)
		}
		switch {
		case b == 0xc2:
			s.pendingC2 = true
		case b == '\t' || b == '\n':
			out = append(out, b)
		case b < 0x20 || b == 0x7f:
			out = append(out, '?')
		default:
			out = append(out, b)
		}
	}
	if len(out) > 0 {
		if _, err := s.w.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (s *SafeWriter) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.pendingC2 {
		return nil
	}
	s.pendingC2 = false
	_, err := s.w.Write([]byte{0xc2})
	return err
}

func Safe(text string) string {
	var buf bytes.Buffer
	w := NewSafeWriter(&buf)
	_, _ = w.Write([]byte(text))
	_ = w.Flush()
	return buf.String()
}

// EscapeJSON makes JSON terminal-safe: encoding/json leaves DEL and C1 controls raw, which some terminals take for
// escape introducers; they become \u007f and \u0080-\u009f (still valid JSON, same text).
func EscapeJSON(b []byte) []byte {
	out := make([]byte, 0, len(b)+16)
	const hex = "0123456789abcdef"
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case c == 0x7f:
			out = append(out, `\u007f`...)
		case c == 0xc2 && i+1 < len(b) && b[i+1] >= 0x80 && b[i+1] <= 0x9f:
			n := b[i+1]
			out = append(out, `\u00`...)
			out = append(out, hex[n>>4], hex[n&0xf])
			i++
		default:
			out = append(out, c)
		}
	}
	return out
}
