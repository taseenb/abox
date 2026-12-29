// Package ops is the operations the web helper and some CLI verbs call. An operation takes typed arguments,
// never prompts or prints; Do audits every write, whatever its outcome.
package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/jsonx"
	"github.com/taseenb/abox/cli/internal/sys"
)

const (
	ViaCLI = "cli"
	ViaWeb = "web"
)

// ViaAsk: the audit line's via for a change applied from an answer's proposal (Actor.Ask).
const ViaAsk = "ask"

// Actor is who asked; Session is a digest prefix, never the web session's token. Ask: the change is an answer's
// proposal applied (abox ask): its audit line says via "ask", its actor still the user or the session; nothing else
// reads it.
type Actor struct {
	Via     string
	User    string
	Session string
	LoginAt time.Time
	Ask     bool
}

type Deps struct {
	S       sys.Session
	P       box.Paths
	Actor   Actor
	Request string
	Warn    func(format string, args ...any)
	Env     *flow.Env
	// Wait, when set, shows words while a long step runs (the CLI's step line); the func it returns ends it.
	Wait func(words string) (done func())
	// Apply: nil is engine.ApplyLocked; a test's fake stands in.
	Apply func(ctx context.Context, b *apply.Box, source string) error
}

func (d Deps) warn(format string, args ...any) {
	if d.Warn != nil {
		d.Warn(format, args...)
	}
}

type Op struct {
	Name string
	// Write is audited; Root needs root. Sensitive: a write that reaches a credential, a secret or the repositories: the
	// web asks it of a fresh login only. Plan: "plan" writes nothing, then "apply" carries the plan's digest.
	Write, Root, Sensitive, Plan bool
	Timeout                      time.Duration
	// Callback: asked from a route of its own (the browser hand-off's callback has no session), never via /api/ops/<op>.
	Callback bool
	// Handoff names the Callback operation that finishes this browser hand-off.
	Handoff  string
	CacheFor time.Duration
	// AnswerMax raises the web server's answer limit (1 MiB); 0: the default.
	AnswerMax int
	Decode    func(raw json.RawMessage) (any, error)
	Run       func(ctx context.Context, d Deps, args any) (any, error)
	// Stream, instead of Run, hands emit its events until the context ends or emit fails; a plain read.
	Stream func(ctx context.Context, d Deps, args any, emit func(any) error) error
	// AuditArgs names the fields the audit line carries: never a value, a key or a body.
	AuditArgs func(args any) map[string]any
	// Harness: an operation on the harness's admin tree, which its page may ask.
	Harness bool
	// Subscription: a write on a provider by its id (args.id), which a harness's page may ask for its own subscription
	// provider only (provider.login: the page seals the key that wins over the harness's sign-in).
	Subscription bool
	// NoPage: abox's own web UI asks it, an extension's page never (it spends a model outside the run budgets).
	NoPage bool
	// OwnHarness: a read of a harness by its id (args.id) that only that harness's own page may ask, beside abox's own
	// web UI (harness.signin: it runs the harness's sign-in status and answers its account).
	OwnHarness bool
	// CLIOnly: only a command on the box asks it (abox admin op, a client's command); it is not in the web's
	// allow-list, so POST /api/ops answers "no such operation".
	CLIOnly bool
	// Body: a Stream op the web asks by POST /api/stream/NAME, its arguments the request's JSON body, never by a GET
	// (abox.ask_stream: a GET's query is too short for a question, and the page asks a GET again when it drops).
	Body bool
	// Proposed: an answer's proposal may name it (abox ask): only such an operation runs for an actor whose
	// Ask is set (a proposal's plan and apply, from the CLI or the web).
	Proposed bool
}

var catalog = map[string]*Op{}

// the page rules (ext.SetPageOps) read the catalog: what an extension's page may ask, and its risk
func init() {
	ext.SetPageOps(func(name string) (ext.PageOp, bool) {
		op, ok := catalog[name]
		if !ok {
			return ext.PageOp{}, false
		}
		return ext.PageOp{Write: op.Write, Sensitive: op.Sensitive, Stream: op.Stream != nil, Callback: op.Callback, Harness: op.Harness,
			Subscription: op.Subscription, NoPage: op.NoPage, OwnHarness: op.OwnHarness}, true
	})
	ext.SetCoreNamespaces(CoreNamespaces)
}

// CoreNamespaces: the core catalog's namespaces, sorted: no extension may take one as its id.
func CoreNamespaces() []string {
	var out []string
	for name := range catalog {
		ns, _, _ := strings.Cut(name, ".")
		if !slices.Contains(out, ns) {
			out = append(out, ns)
		}
	}
	slices.Sort(out)
	return out
}

// register adds the operations, then checks them: a hand-off names its callback, registered in the same call.
func register(ops ...*Op) {
	for _, op := range ops {
		if _, dup := catalog[op.Name]; dup {
			panic("ops: a duplicate operation: " + op.Name)
		}
		catalog[op.Name] = op
	}
	for _, op := range ops {
		if err := checkOp(op); err != nil {
			panic("ops: " + op.Name + ": " + err.Error())
		}
	}
}

func checkOp(op *Op) error {
	switch {
	case op.Name == "" || op.Decode == nil || op.Timeout <= 0:
		return errors.New("an operation needs a name, a decoder and a timeout")
	case (op.Run == nil) == (op.Stream == nil):
		return errors.New("an operation has Run or Stream, one of them")
	case op.CacheFor != 0 && (op.Write || op.Sensitive || op.Plan || op.Callback || op.CacheFor < 0):
		return errors.New("only a plain read keeps its answer")
	case op.Stream != nil && (op.Write || op.Sensitive || op.Plan || op.Callback || op.CacheFor != 0 || op.AnswerMax != 0):
		return errors.New("a streaming operation is a plain read")
	case op.Body && op.Stream == nil:
		return errors.New("only a streaming operation takes its arguments as a body")
	case op.Stream != nil && op.Timeout > StreamTimeout:
		return fmt.Errorf("a streaming operation lives at most %v", StreamTimeout)
	case op.Handoff != "":
		next, ok := catalog[op.Handoff]
		if !op.Write || op.Callback || op.Stream != nil || !ok || !next.Callback {
			return errors.New("a hand-off is a write that names a callback operation")
		}
	}
	return nil
}

func Lookup(name string) (*Op, bool) {
	op, ok := catalog[name]
	return op, ok
}

func Must(name string) *Op {
	op, ok := catalog[name]
	if !ok {
		panic("ops: no operation " + name)
	}
	return op
}

type Kind string

const (
	KindBadRequest Kind = "bad-request"
	KindRefused    Kind = "refused"
	KindFreshLogin Kind = "fresh-login"
	KindConflict   Kind = "conflict"
	KindFailed     Kind = "failed"
	// KindCancelled: its caller went (a stream's); nobody reads the answer, the audit line says it.
	KindCancelled Kind = "cancelled"
	// KindBadCursor: the journal cannot start after the given cursor (journal.follow); a view reads its last lines.
	KindBadCursor Kind = "bad-cursor"
)

// Error: Hint is the next step in the web UI's words, when the web has its own (the page reads it, never Detail's words).
type Error struct {
	Kind    Kind
	Detail  string
	Hint    string
	Err     error
	Planned *Planned
}

func (e *Error) Error() string { return e.Detail }

func (e *Error) Unwrap() error { return e.Err }

func Refused(format string, args ...any) error {
	return &Error{Kind: KindRefused, Detail: fmt.Sprintf(format, args...)}
}

func Conflict(format string, args ...any) error {
	return &Error{Kind: KindConflict, Detail: fmt.Sprintf(format, args...)}
}

func BadRequest(format string, args ...any) error {
	return &Error{Kind: KindBadRequest, Detail: fmt.Sprintf(format, args...)}
}

func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return KindFailed
}

func Outcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case KindOf(err) == KindFailed:
		return "failed"
	case KindOf(err) == KindCancelled:
		return "cancelled"
	}
	return "refused"
}

// Do audits a write after it ends, whatever its outcome; an audit failure is only a warning.
func Do(ctx context.Context, d Deps, op *Op, args any) (any, error) {
	if op.Run == nil {
		return nil, BadRequest("%s streams and has no single answer. Run abox journal --json -f to follow the journal", op.Name)
	}
	if d.Request == "" {
		d.Request = newID()
	}
	start := d.S.Now()
	var res any
	var err error
	if d.Actor.Ask && !op.Proposed {
		err = Refused("%s is not a change an answer may propose", op.Name)
	} else {
		// a write made through a CLI flow audits itself
		res, err = op.Run(flow.InOperation(ctx), d, args)
	}
	if op.Write {
		if aerr := Audit(context.WithoutCancel(ctx), d, op, args, err, d.S.Now().Sub(start)); aerr != nil {
			d.warn("the audit trail %s was not written: %v", AuditPath(d.P), aerr)
		}
	}
	return res, err
}

// DoStream runs a Stream op in this process (abox ask on the box), each event given to emit as the op writes it; emit's
// error ends the op's context. Its timeout is the op's.
func DoStream(ctx context.Context, d Deps, op *Op, args any, emit func(any) error) error {
	if op.Stream == nil {
		return BadRequest("%s does not stream", op.Name)
	}
	if d.Request == "" {
		d.Request = newID()
	}
	ctx, cancel := context.WithTimeout(ctx, op.Timeout)
	defer cancel()
	return op.Stream(flow.InOperation(ctx), d, args, func(ev any) error {
		if err := emit(ev); err != nil {
			cancel()
			return err
		}
		return nil
	})
}

// CLIDeps: the admin is SUDO_USER, else `id -un`, else root.
func CLIDeps(ctx context.Context, s sys.Session, p box.Paths, warn func(string, ...any)) Deps {
	user := s.Getenv("SUDO_USER")
	if user == "" {
		user = "root"
		if res, err := s.Runner.Run(ctx, sys.Cmd{Name: "id", Args: []string{"-un"}, Timeout: sys.TimeoutQuick}); err == nil && res.OK() {
			if name := strings.TrimSpace(string(res.Stdout)); name != "" {
				user = name
			}
		}
	}
	return Deps{S: s, P: p, Actor: Actor{Via: ViaCLI, User: user}, Warn: warn}
}

// strict: absent or null is A's zero value; any other mismatch is a bad request naming the field, never its value.
func strict[A any](raw json.RawMessage) (any, error) {
	var a A
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return a, nil
	}
	if err := jsonx.Strict(trimmed, &a); errors.Is(err, jsonx.ErrTrailing) {
		return nil, BadRequest("the arguments are more than one value")
	} else if err != nil {
		return nil, BadRequest("the arguments do not fit: %s", decodeProblem(err))
	}
	return a, nil
}

// decodeProblem never echoes the request, only field names.
func decodeProblem(err error) string {
	var key *jsonx.KeyError
	if errors.As(err, &key) {
		if key.Twice {
			return "a field is given twice"
		}
		return key.Name + " is written in another case"
	}
	var typ *json.UnmarshalTypeError
	if errors.As(err, &typ) && typ.Field != "" {
		return fmt.Sprintf("%s is not a %s", typ.Field, typ.Type)
	}
	if typ != nil && typ.Type != nil && typ.Type.Kind() == reflect.String {
		return "a field is not a string" // a field's own decoder (a secret's) is not told its name
	}
	if strings.HasPrefix(err.Error(), "json: unknown field ") {
		return "an unknown field"
	}
	return "not the operation's JSON object"
}

func typed[A, R any](run func(context.Context, Deps, A) (R, error)) func(context.Context, Deps, any) (any, error) {
	return func(ctx context.Context, d Deps, args any) (any, error) {
		a, ok := args.(A)
		if !ok {
			return nil, BadRequest("arguments of the wrong kind (%T)", args)
		}
		res, err := run(ctx, d, a)
		if err != nil {
			return nil, err
		}
		return res, nil
	}
}

type NoArgs struct{}
