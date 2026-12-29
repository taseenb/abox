package ops

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/jsonx"
	"github.com/taseenb/abox/cli/internal/secret"
)

// The admin helper's protocol: one request line from the web server in, one answer line out. Nothing of a request is
// repeated in an answer but its id and a known operation's name.

const (
	MaxRequest = 1 << 20
	FreshLogin = 10 * time.Minute
	loginSkew  = time.Minute
)

type Request struct {
	V     int             `json:"v"`
	ID    string          `json:"id"`
	Op    string          `json:"op"`
	Args  json.RawMessage `json:"args"`
	Actor RequestActor    `json:"actor"`
}

type RequestActor struct {
	Session string `json:"session"`
	LoginAt string `json:"login_at"`
	// Ask: the request is an answer's proposal's plan or apply, from the web's Review; only a Proposed
	// operation takes it, and its audit line says via "ask".
	Ask bool `json:"ask,omitempty"`
}

type Answer struct {
	ID     string       `json:"id"`
	OK     bool         `json:"ok"`
	Result any          `json:"result,omitempty"`
	Error  *AnswerError `json:"error,omitempty"`
}

type AnswerError struct {
	Kind   Kind        `json:"kind"`
	Detail string      `json:"detail"`
	Hint   string      `json:"hint,omitempty"`
	Plan   *apply.Plan `json:"plan,omitempty"`
	Digest string      `json:"digest,omitempty"`
	// ExtensionsFailed: an apply that failed only in these extensions (apply.ExtensionsFailed): the core applied the
	// configuration, and the web says so ("The configuration was applied, but extension X failed")
	ExtensionsFailed []string `json:"extensions_failed,omitempty"`
}

var (
	requestID = regexp.MustCompile(`^[0-9a-f]{16}$`)
	sessionID = regexp.MustCompile(`^[0-9a-f]{8}$`)
)

func AllowedPeer(unit string) bool { return unit == box.WebUnit }

func ReadRequest(in io.Reader) ([]byte, error) {
	r := bufio.NewReaderSize(io.LimitReader(in, MaxRequest+1), MaxRequest+1)
	line, err := r.ReadSlice('\n')
	// the line is a slice of the reader's buffer, wiped once copied (a request may carry a secret)
	defer secret.Wipe(line)
	if err != nil {
		if errors.Is(err, bufio.ErrBufferFull) || len(line) > MaxRequest {
			return nil, BadRequest("the request is too long")
		}
		return nil, BadRequest("no request line")
	}
	return append([]byte(nil), line[:len(line)-1]...), nil
}

// ParseRequest refuses unknown fields at every level but the arguments, which the operation decodes.
func ParseRequest(line []byte, lookup func(string) (*Op, bool)) (Request, *Op, time.Time, error) {
	if len(line) > MaxRequest {
		return Request{}, nil, time.Time{}, BadRequest("the request is too long")
	}
	var r Request
	if err := jsonx.Strict(line, &r); errors.Is(err, jsonx.ErrTrailing) {
		return Request{}, nil, time.Time{}, BadRequest("the request is more than one value")
	} else if err != nil {
		return Request{}, nil, time.Time{}, BadRequest("the request is not one JSON object of the helper's fields")
	}
	if !requestID.MatchString(r.ID) {
		return Request{}, nil, time.Time{}, BadRequest("the request's id is not 16 hex digits")
	}
	if r.V != 1 {
		return r, nil, time.Time{}, BadRequest("the request's version is not 1")
	}
	op, ok := lookup(r.Op)
	if !ok {
		return r, nil, time.Time{}, Refused("no such operation")
	}
	if !sessionID.MatchString(r.Actor.Session) {
		return r, op, time.Time{}, BadRequest("the request's session is not 8 hex digits")
	}
	login, err := time.Parse(time.RFC3339, r.Actor.LoginAt)
	if err != nil {
		return r, op, time.Time{}, BadRequest("the request's login time is not RFC 3339")
	}
	return r, op, login, nil
}

func WebDeps(base Deps, r Request, login time.Time) Deps {
	d := base
	d.Actor = Actor{Via: ViaWeb, Session: r.Actor.Session, LoginAt: login, Ask: r.Actor.Ask}
	d.Request = r.ID
	return d
}

// Handle: a sensitive operation of a login older than FreshLogin is refused. Past its Timeout the context ends the
// operation and Do audits it as failed; the helper unit's RuntimeMaxSec, which kills it unaudited, is the backstop.
func Handle(ctx context.Context, d Deps, op *Op, r Request) Answer {
	ctx, cancel := context.WithTimeout(ctx, op.Timeout)
	defer cancel()
	refuse := func(err error) Answer {
		if op.Write {
			if aerr := Audit(context.WithoutCancel(ctx), d, op, nil, err, 0); aerr != nil {
				d.warn("the audit trail %s was not written: %v", AuditPath(d.P), aerr)
			}
		}
		return Fail(r.ID, err)
	}
	now := d.S.Now()
	if d.Actor.LoginAt.After(now.Add(loginSkew)) {
		return refuse(BadRequest("the request's login time is in the future"))
	}
	if op.Sensitive && now.Sub(d.Actor.LoginAt) > FreshLogin {
		return refuse(&Error{Kind: KindFreshLogin, Detail: op.Name + " needs a login of the last 10 minutes. Run abox web to open a fresh link"})
	}
	args, err := op.Decode(r.Args)
	if err != nil {
		return refuse(err)
	}
	res, err := Do(ctx, d, op, args)
	if err != nil {
		return Fail(r.ID, err)
	}
	return Answer{ID: r.ID, OK: true, Result: res}
}

func Fail(id string, err error) Answer {
	ae := &AnswerError{Kind: KindOf(err), Detail: err.Error(), ExtensionsFailed: apply.FailedIDs(err)}
	var e *Error
	if errors.As(err, &e) {
		ae.Hint = e.Hint
		if e.Planned != nil {
			ae.Plan, ae.Digest = e.Planned.Plan, e.Planned.Digest
		}
	}
	return Answer{ID: id, Error: ae}
}

func (a Answer) Line() []byte {
	line, err := lineOf(a)
	if err != nil {
		line, _ = lineOf(Fail(a.ID, errors.New("the result could not be written")))
	}
	return line
}

// lineOf is v as one line of JSON without HTML escapes (they could push an answer past the web's 1 MiB).
func lineOf(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
