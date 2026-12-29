package ask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// The harness's ask operation (agent-harness@1: POST /ask), asked by root on the harness's socket as the doctor asks
// its /health.

// HarnessWait bounds one question: the harness's own bound (120 s) and the time to say so.
const HarnessWait = 150 * time.Second

// dialWait: how long a question dials again a harness socket that does not answer yet (its harness restarting), every
// dialPoll, before abox refuses it.
var dialWait, dialPoll = 5 * time.Second, 250 * time.Millisecond

const (
	// TextMax: the longest answer text the harness gives.
	TextMax = 65536
	// answerMax: the longest answer body read.
	answerMax = 1 << 20
)

// Request is the operation's body; Model always given (root resolves it).
type Request struct {
	Question string `json:"question"`
	Context  string `json:"context"`
	Model    string `json:"model"`
	// Chosen: the model was chosen for this question (--model), not by the box's setting; only the refusal's words read it
	Chosen bool `json:"-"`
}

// Answer is the harness's answer: Model the reference that answered, CostUSD 0 when Unpriced.
type Answer struct {
	Text     string  `json:"text"`
	Model    string  `json:"model"`
	CostUSD  float64 `json:"costUSD"`
	Unpriced bool    `json:"unpriced"`
}

// Refusal: abox refused the question: the harness has no ask operation (ErrNoAsk) or is not reached (down), it is signed
// out, the model is unknown, the question is too long, another one is being answered. Failure: the harness asked and
// the model failed (its kind `failed`: a provider's error, a rate limit, an overload, no answer in time). Any other
// error is a failure too (the harness's answer cannot be read, or came too late).
type (
	Refusal struct{ text string }
	Failure struct{ text string }
)

func (r *Refusal) Error() string { return r.text }

func (f *Failure) Error() string { return f.text }

// ErrNoAsk: the harness has no ask operation (an older or another harness).
var ErrNoAsk error = &Refusal{"this box's harness does not answer questions"}

// Harness reaches one harness's socket; Dial nil is the system's. Revision: the agent-harness@1 revision its manifest
// names (provides.K.revision): 1 has no ask_stream, which is then never asked (a server built for it may answer the
// unknown route before it reads the body, and close: a broken pipe, not its 404); 0, not known, asks it.
type Harness struct {
	ID       string
	Socket   string
	Revision int
	Dial     func(ctx context.Context, network, addr string) (net.Conn, error)
}

// HarnessOf: the harness id's agent-harness@1 socket under the box's root (the test build follows a link to its folder:
// a socket path holds 103 bytes at most on macOS).
func HarnessOf(files sys.FS, p box.Paths, id string) Harness {
	folder := p.Root + ext.SvcFolder(ext.HarnessContract)
	if testhooks.On {
		if target, err := files.Readlink(folder); err == nil && filepath.IsAbs(target) {
			folder = target
		}
	}
	return Harness{ID: id, Socket: folder + "/" + filepath.Base(ext.SvcSocket(id, ext.HarnessContract))}
}

// Ask asks the question; a refusal (Refusal) and the model's failure (Failure) are plain errors, the next command in a
// refusal; ctx's end closes the request, and the harness ends the model's turn.
func (h Harness) Ask(ctx context.Context, req Request) (Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, HarnessWait)
	defer cancel()
	res, err := h.post(ctx, "/ask", req, "application/json")
	if err != nil {
		return Answer{}, err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, answerMax+1))
	switch {
	case err != nil && errors.Is(ctx.Err(), context.Canceled):
		// a cancel while the answer is read is a cancel, never a cut answer
		return Answer{}, ctx.Err()
	case err != nil:
		return Answer{}, fmt.Errorf("the harness %s's answer was cut short: %v", h.ID, err)
	case len(data) > answerMax:
		return Answer{}, fmt.Errorf("the harness %s's answer is longer than %d bytes", h.ID, answerMax)
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMethodNotAllowed:
		// the operation never answers 404: a harness without it answers an unknown route so
		return Answer{}, ErrNoAsk
	}
	if res.StatusCode != http.StatusOK {
		return Answer{}, harnessError(res.StatusCode, data, req)
	}
	var a Answer
	if err := json.Unmarshal(data, &a); err != nil {
		return Answer{}, fmt.Errorf("the harness %s's answer does not have the expected form: %v", h.ID, err)
	}
	switch {
	case len(a.Text) > TextMax:
		return Answer{}, fmt.Errorf("the harness %s's answer text is longer than %d bytes", h.ID, TextMax)
	case a.Model == "" || !box.ValidModelRef(a.Model):
		return Answer{}, fmt.Errorf("the harness %s's answer does not name the model that answered", h.ID)
	case math.IsNaN(a.CostUSD) || math.IsInf(a.CostUSD, 0) || a.CostUSD < 0:
		return Answer{}, fmt.Errorf("the harness %s's answer has no valid cost", h.ID)
	case a.Unpriced:
		a.CostUSD = 0
	}
	return a, nil
}

// post sends the request to path on the harness's socket, accepting accept; ctx's end, its deadline and a harness not
// reached within dialWait are its errors (a cancel, a plain error, a refusal). The caller closes the answer's body: its
// connection is the request's alone.
func (h Harness) post(ctx context.Context, path string, req Request, accept string) (*http.Response, error) {
	dial := h.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	wait, poll := dialWait, dialPoll
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialAgain(ctx, dial, h.Socket, wait, poll)
		}}
	client := &http.Client{Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://abox"+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", accept)
	res, err := client.Do(hr)
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		if err == nil {
			_ = res.Body.Close()
		}
		return nil, ctx.Err()
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		if err == nil {
			_ = res.Body.Close()
		}
		return nil, fmt.Errorf("the harness %s gave no answer in %d s. Run sudo abox doctor to check that it runs", h.ID, int(HarnessWait.Seconds()))
	case err != nil:
		return nil, &Refusal{fmt.Sprintf("the harness %s does not answer. Run sudo abox doctor to see why", h.ID)}
	}
	return res, nil
}

// dialAgain dials socket until it answers, every poll within wait, or ctx ends: the last dial's error then. Only a
// socket a restart leaves (none yet, or none listening) is dialled again; any other error (a permission, a path that is
// no socket) is the answer at once.
func dialAgain(ctx context.Context, dial func(context.Context, string, string) (net.Conn, error), socket string,
	wait, poll time.Duration) (net.Conn, error) {
	until := time.Now().Add(wait)
	for {
		conn, err := dial(ctx, "unix", socket)
		restarting := errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED)
		if err == nil || !restarting || ctx.Err() != nil || !time.Now().Add(poll).Before(until) {
			return conn, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(poll):
		}
	}
}

// errorBody is the contract's HarnessErrorBody.
type errorBody struct {
	Error string `json:"error"`
	Kind  string `json:"kind"`
	Hint  string `json:"hint"`
}

// harnessError: the harness's words as one plain line, by its kind (never by the words): `failed` the model's failure,
// any other kind a refusal. A model this harness cannot run is named once (words that start with it say "it") and the
// fix that fits follows: another --model, or the command that sets the box's model.
func harnessError(status int, data []byte, req Request) error {
	var b errorBody
	if json.Unmarshal(data, &b) != nil || strings.TrimSpace(b.Error) == "" {
		return fmt.Errorf("the harness answered HTTP %d", status)
	}
	text := oneLine(b.Error)
	if b.Kind == "model_unusable" {
		fix := "Run sudo abox model set abox REF to choose another"
		if req.Chosen {
			fix = "Pass another model with --model, or leave --model out to use the box's model"
		}
		return &Refusal{fmt.Sprintf("the model %s cannot answer: %s. %s", req.Model, itFor(text, req.Model), fix)}
	}
	if hint := oneLine(b.Hint); hint != "" {
		text += " (" + hint + ")"
	}
	if b.Kind == "failed" {
		return &Failure{text}
	}
	return &Refusal{text}
}

// itFor: words whose subject is the model (provider/model, with or without its #variant) say "it" instead.
func itFor(text, model string) string {
	for _, name := range []string{model, strings.SplitN(model, "#", 2)[0]} {
		if rest, ok := strings.CutPrefix(text, name+" "); ok && name != "" {
			return "it " + rest
		}
	}
	return text
}

// oneLine: s on one line, at most lineMax bytes.
func oneLine(s string) string {
	return cut(strings.Join(strings.Fields(s), " "), lineMax)
}
