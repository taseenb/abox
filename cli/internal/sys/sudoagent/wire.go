package sudoagent

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// The wire: one request line and one reply line of JSON per connection. A password travels base64-encoded in bytes
// abox owns and wipes (the reply is built by hand, never through a pooled encoder).

const maxLine = 16 << 10

type request struct {
	Op       string `json:"op"`
	Box      string `json:"box,omitempty"`
	Dest     string `json:"dest,omitempty"`
	Password []byte `json:"password,omitempty"`
	TTL      int64  `json:"ttl_s,omitempty"`
}

// Entry is a remembered password's box and limit (never the password).
type Entry struct {
	Box   string    `json:"box"`
	Dest  string    `json:"dest"`
	Until time.Time `json:"until"`
}

type reply struct {
	OK       bool    `json:"ok"`
	Error    string  `json:"error,omitempty"`
	Password []byte  `json:"password,omitempty"`
	Forgot   int     `json:"forgot,omitempty"`
	Entries  []Entry `json:"entries,omitempty"`
}

var errNone = errors.New("no password is remembered for this box")

func decodeRequest(line []byte) (request, error) {
	var r request
	if err := json.Unmarshal(line, &r); err != nil {
		wipe(r.Password) // a field of the wrong type fails after the password was decoded
		return request{}, errors.New("the request is not JSON")
	}
	return r, nil
}

func decodeReply(line []byte) (reply, error) {
	var r reply
	if err := json.Unmarshal(line, &r); err != nil {
		return reply{}, errors.New("the agent's reply is not JSON")
	}
	return r, nil
}

func encodeOK() []byte { return []byte("{\"ok\":true}\n") }

func encodeError(msg string) []byte {
	b, _ := json.Marshal(reply{Error: msg})
	return append(b, '\n')
}

func encodeForgot(n int) []byte { return []byte(fmt.Sprintf("{\"ok\":true,\"forgot\":%d}\n", n)) }

func encodeList(list []Entry) []byte {
	b, _ := json.Marshal(reply{OK: true, Entries: list})
	return append(b, '\n')
}

func encodePassword(pw []byte) []byte {
	return encodeWithPassword(`{"ok":true,"password":"`, pw, `"}`)
}

// encodeWithPassword is head + base64(pw) + tail + "\n" in one buffer the caller wipes.
func encodeWithPassword(head string, pw []byte, tail string) []byte {
	n := base64.StdEncoding.EncodedLen(len(pw))
	out := make([]byte, len(head), len(head)+n+len(tail)+1)
	copy(out, head)
	out = out[:len(head)+n]
	base64.StdEncoding.Encode(out[len(head):], pw)
	out = append(out, tail...)
	return append(out, '\n')
}

func encodePut(box, dest string, pw []byte, ttl time.Duration) []byte {
	b, _ := json.Marshal(box)
	d, _ := json.Marshal(dest)
	head := `{"op":"put","box":` + string(b) + `,"dest":` + string(d) + `,"ttl_s":` + fmt.Sprint(int64(ttl/time.Second)) + `,"password":"`
	return encodeWithPassword(head, pw, `"}`)
}

func encodeRequest(r request) []byte {
	b, _ := json.Marshal(r)
	return append(b, '\n')
}

// readLine reads up to the first newline (without it), at most limit bytes, byte by byte into one buffer it owns.
func readLine(r io.Reader, limit int) ([]byte, error) {
	buf := make([]byte, 0, 256)
	one := make([]byte, 1)
	for {
		n, err := r.Read(one)
		if n == 1 {
			if one[0] == '\n' {
				return buf, nil
			}
			if len(buf) >= limit {
				wipe(buf)
				return nil, errors.New("the line is too long")
			}
			if len(buf) == cap(buf) {
				grown := make([]byte, len(buf), 2*cap(buf))
				copy(grown, buf)
				wipe(buf)
				buf = grown
			}
			buf = append(buf, one[0])
			continue
		}
		if err != nil {
			wipe(buf)
			if errors.Is(err, io.EOF) {
				return nil, errors.New("the connection closed before a whole line")
			}
			return nil, err
		}
	}
}
