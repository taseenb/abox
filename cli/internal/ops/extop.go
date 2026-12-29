package ops

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/jsonx"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// An installed extension's declared op as a catalog operation ID.NAME. It runs as the extension; its answer's effects
// are checked against its declarations here, then applied and audited.

// extOpGrace: how much longer than the op's own bound the helper waits for it (its effects: a seal, a config sync).
const extOpGrace = configTimeout

// HandoffFlowTTL: a hand-off's form is good for this long (the web server keeps it at most 15 minutes too).
const HandoffFlowTTL = 15 * time.Minute

// LookupIn: the core catalog's operation name, else an installed extension's consented op ID.NAME.
func LookupIn(files sys.FS, p box.Paths) func(name string) (*Op, bool) {
	return func(name string) (*Op, bool) {
		if op, ok := Lookup(name); ok {
			return op, true
		}
		id, opName, ok := ext.SplitOpName(name)
		if !ok || slices.Contains(CoreNamespaces(), id) {
			return nil, false
		}
		m := InstalledManifest(files, p, id)
		if m == nil {
			return nil, false
		}
		o, ok := m.Ops[opName]
		if !ok {
			return nil, false
		}
		return ExtOp(m, opName, o), true
	}
}

// InstalledIDs: the ids of the extensions installed (settled) on the box at p, sorted.
func InstalledIDs(files sys.FS, p box.Paths) []string {
	data, err := files.ReadFile(p.Instance)
	if err != nil {
		return nil
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return nil
	}
	state, err := ext.StateOf(in)
	if err != nil {
		return nil
	}
	var ids []string
	for id, inst := range state {
		if inst.Settled() {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// InstalledManifest: extension id's recorded (consented) manifest on the box at p, nil unless it is installed.
func InstalledManifest(files sys.FS, p box.Paths, id string) *ext.Manifest {
	data, err := files.ReadFile(p.Instance)
	if err != nil {
		return nil
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return nil
	}
	state, err := ext.StateOf(in)
	if err != nil {
		return nil
	}
	inst, ok := state[id]
	if !ok || !inst.Settled() {
		return nil
	}
	return ext.RecordedOr(inst, nil)
}

// ExtOpArgs: an extension op's request, decoded; the run fills what its audit line says.
type ExtOpArgs struct {
	Values map[string]any
	// Origin: a hand-off's begin: the web page's own origin (the web server's word, a loopback host only).
	Origin string
	// Code and Kept: a callback's, from the web server's hand-off route.
	Code string
	Kept json.RawMessage
	// SecretFiles: the CLI's secret arguments, each from a file or "-" (standard input), read here (ext op --secret).
	SecretFiles map[string]string

	secrets []string
	sealed  []string
	set     []string
	exit    int
	ran     bool
}

// ExtOp: extension m's op name as an operation.
func ExtOp(m *ext.Manifest, name string, o ext.AdminOp) *Op {
	op := &Op{Name: ext.OpName(m.ID, name), Write: o.Audited(), Root: true, Sensitive: o.Sensitive, Callback: o.Callback,
		Timeout: time.Duration(o.Timeout())*time.Second + extOpGrace}
	if o.Handoff != nil {
		op.Handoff = ext.OpName(m.ID, o.Handoff.Callback)
	}
	op.Decode = func(raw json.RawMessage) (any, error) { return decodeExtOp(o, raw) }
	op.Run = func(ctx context.Context, d Deps, args any) (any, error) {
		a, ok := args.(*ExtOpArgs)
		if !ok {
			return nil, BadRequest("arguments of the wrong kind (%T)", args)
		}
		return runExtOp(ctx, d, m.ID, name, a)
	}
	op.AuditArgs = func(args any) map[string]any {
		a, ok := args.(*ExtOpArgs)
		if !ok {
			return nil
		}
		out := map[string]any{}
		for k, v := range a.Values {
			if !o.Sensitive && !slices.Contains(a.secrets, k) {
				out[k] = v
			}
		}
		out["sealed"], out["set"] = nonNil(a.sealed), nonNil(a.set)
		if a.ran {
			out["exit"] = a.exit
		}
		return out
	}
	return op
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func decodeExtOp(o ext.AdminOp, raw json.RawMessage) (any, error) {
	trimmed := bytes.TrimSpace(raw)
	a := &ExtOpArgs{Values: map[string]any{}, secrets: o.SecretArgs()}
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return a, nil
	}
	if o.Callback {
		var cb struct {
			Code string          `json:"code"`
			Kept json.RawMessage `json:"kept"`
		}
		if err := jsonx.Strict(trimmed, &cb); err != nil {
			return nil, BadRequest("a callback's arguments are code and kept")
		}
		a.Code, a.Kept = cb.Code, cb.Kept
		return a, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var values map[string]any
	if err := dec.Decode(&values); err != nil || dec.More() {
		return nil, BadRequest("the arguments are not one JSON object")
	}
	if o.Handoff != nil {
		if origin, ok := values["return_origin"]; ok {
			s, _ := origin.(string)
			if !loopbackOrigin(s) {
				return nil, BadRequest("return_origin is not the web page's loopback origin")
			}
			a.Origin = s
			delete(values, "return_origin")
		}
	}
	if err := ext.DecodeOpArgs(o, values); err != nil {
		return nil, BadRequest("the arguments do not fit: %v", err)
	}
	a.Values = values
	return a, nil
}

// loopbackOrigin: http://HOST[:PORT] with a loopback HOST (the web server listens there only).
func loopbackOrigin(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" || u.Path != "" || u.User != nil || u.RawQuery != "" {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// opAnswer is an op's stdout: any other key refuses it.
type opAnswer struct {
	Result  json.RawMessage            `json:"result"`
	Seal    map[string]string          `json:"seal"`
	Set     map[string]json.RawMessage `json:"set"`
	Handoff *opHandoff                 `json:"handoff"`
}

type opHandoff struct {
	Action string            `json:"action"`
	Fields map[string]string `json:"fields"`
	Keep   json.RawMessage   `json:"keep"`
}

// Begun is a hand-off's begin as the web server keeps it; the browser is told none of it.
type Begun struct {
	PostURL   string            `json:"post_url"`
	Fields    map[string]string `json:"fields"`
	State     string            `json:"state"`
	ExpiresAt string            `json:"expires_at"`
	Keep      json.RawMessage   `json:"keep,omitempty"`
	Result    json.RawMessage   `json:"result,omitempty"`
}

func runExtOp(ctx context.Context, d Deps, id, name string, a *ExtOpArgs) (any, error) {
	if err := readSecretFiles(d, a); err != nil {
		return nil, err
	}
	w, err := credsWorld(ctx, d)
	if err != nil {
		return nil, credsError(err, "the box could not be read")
	}
	runner, err := engine.NewOpRunner(ctx, w.Box())
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	call, err := runner.Prepare(id, name)
	if errors.Is(err, engine.ErrOpRefused) {
		return nil, Refused("%s", strings.TrimPrefix(err.Error(), engine.ErrOpRefused.Error()+": "))
	} else if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	o := call.Op
	if len(a.SecretFiles) > 0 {
		if err := ext.DecodeOpArgs(o, a.Values); err != nil {
			return nil, BadRequest("the arguments do not fit: %v", err)
		}
	}
	request := engine.OpRequest{Op: name, Args: a.Values, Options: call.Options, Box: map[string]any{}}
	if o.Callback {
		request.Args = map[string]any{"code": a.Code, "kept": a.Kept}
	}
	if a.Origin != "" {
		request.Box["web_origin"] = a.Origin
		request.Box["callback_url"] = a.Origin + "/api/handoff/callback"
	}
	var stderr io.Writer = io.Discard
	if d.Actor.Via == ViaCLI && d.Env != nil {
		stderr = d.Env.Err
	}
	out, exit, err := call.Run(ctx, d.S.Runner, request, stderr)
	a.ran, a.exit = true, exit
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	defer secret.Wipe(out)
	ans, err := checkAnswer(call.M, o, out, a)
	if err != nil {
		return nil, Refused("%s's answer was refused, so none of it was applied: %v", ext.OpName(id, name), err)
	}
	seal := map[string]secret.Secret{}
	for k, v := range ans.Seal {
		seal[k] = secret.FromString(v)
	}
	set := map[string]any{}
	for k, raw := range ans.Set {
		set[k], _ = decodeValue(raw)
	}
	if len(seal) > 0 || len(set) > 0 {
		apply := func() (err error) {
			a.sealed, a.set, err = w.OpEffects(id, seal, set)
			return err
		}
		if len(set) > 0 {
			if admin, aerr := adminOf(ctx, d); aerr == nil {
				if info, serr := d.S.FS.Stat(admin.File); serr == nil && info.Mode().IsRegular() {
					held, herr := holdAdminFile(ctx, d, admin)
					if herr != nil {
						return nil, herr
					}
					defer held.Release()
				}
			}
		}
		err = locked(ctx, d, w, apply)
		for _, s := range seal {
			s.Destroy()
		}
		if err != nil {
			return nil, credsError(err, "the op's effects were not applied")
		}
	}
	if ans.Handoff != nil {
		return begun(ans)
	}
	if len(ans.Result) == 0 {
		return json.RawMessage("null"), nil
	}
	return ans.Result, nil
}

func sortedNames[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func decodeValue(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	err := dec.Decode(&v)
	return v, err
}

// checkAnswer: strictly decoded, every effect one the op declares, no secret argument echoed. One refusal refuses it
// whole.
func checkAnswer(m *ext.Manifest, o ext.AdminOp, out []byte, a *ExtOpArgs) (*opAnswer, error) {
	var ans opAnswer
	if err := jsonx.Strict(bytes.TrimSpace(out), &ans); err != nil {
		return nil, errors.New("it is not one JSON object of result, seal, set and handoff")
	}
	for _, k := range sortedNames(ans.Seal) {
		if !slices.Contains(o.Seals, k) {
			return nil, fmt.Errorf("seal names %s, which the op may not seal", k)
		}
		if ans.Seal[k] == "" {
			return nil, fmt.Errorf("seal's %s is empty", k)
		}
	}
	for _, k := range sortedNames(ans.Set) {
		if !slices.Contains(o.Sets, k) {
			return nil, fmt.Errorf("set names %s, which the op may not set", k)
		}
		v, err := decodeValue(ans.Set[k])
		if err != nil {
			return nil, fmt.Errorf("set's %s is not a JSON value", k)
		}
		if err := m.CheckOptionValue(k, v); err != nil {
			return nil, fmt.Errorf("the option %s refuses the value that set gives it", k)
		}
	}
	if h := ans.Handoff; h != nil {
		if o.Handoff == nil {
			return nil, errors.New("the answer has a handoff, but the op declares no hand-off")
		}
		u, err := url.Parse(h.Action)
		if err != nil || !slices.Contains(o.Handoff.Origins, ext.OriginOf(h.Action)) || u.User != nil || u.Fragment != "" {
			return nil, errors.New("handoff.action is not a URL of the op's origins")
		}
		if u.Query().Has("state") || h.Fields["state"] != "" {
			return nil, errors.New("handoff.action must not carry a state, because abox adds its own")
		}
		if len(h.Keep) > ext.OpKeepMax {
			return nil, fmt.Errorf("handoff.keep is longer than %d bytes", ext.OpKeepMax)
		}
		if len(h.Keep) > 0 && !bytes.HasPrefix(bytes.TrimSpace(h.Keep), []byte("{")) {
			return nil, errors.New("handoff.keep is not a JSON object")
		}
	}
	// a seal of the op's own credential may carry a secret argument (the token it was given); nothing else may
	rest := ans
	rest.Seal = nil
	shown, err := json.Marshal(rest)
	if err != nil {
		return nil, errors.New("it is not one JSON object of result, seal, set and handoff")
	}
	// compared as decoded text, not as JSON: an escape (json.Marshal's \u003c, an op's own) hides no secret
	var texts []string
	var doc any
	if err := json.Unmarshal(shown, &doc); err != nil {
		return nil, errors.New("it is not one JSON object of result, seal, set and handoff")
	}
	stringsOf(doc, &texts)
	for _, k := range a.secrets {
		v, ok := a.Values[k].(string)
		if !ok || len(v) < 4 {
			continue
		}
		for _, t := range texts {
			if strings.Contains(t, v) {
				return nil, fmt.Errorf("it holds the secret argument %s", k)
			}
		}
	}
	return &ans, nil
}

// stringsOf: every string in a decoded JSON value, its objects' keys too (a hand-off's keep, its fields, as text).
func stringsOf(v any, out *[]string) {
	switch v := v.(type) {
	case string:
		*out = append(*out, v)
	case []any:
		for _, e := range v {
			stringsOf(e, out)
		}
	case map[string]any:
		for k, e := range v {
			*out = append(*out, k)
			stringsOf(e, out)
		}
	}
}

// begun: the hand-off's form with abox's state added to its action (the op never sees it).
func begun(ans *opAnswer) (*Begun, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	state := hex.EncodeToString(b[:])
	u, _ := url.Parse(ans.Handoff.Action)
	q := u.Query()
	q.Set("state", state)
	u.RawQuery = q.Encode()
	fields := ans.Handoff.Fields
	if fields == nil {
		fields = map[string]string{}
	}
	return &Begun{PostURL: u.String(), Fields: fields, State: state, ExpiresAt: time.Now().Add(HandoffFlowTTL).UTC().Format(time.RFC3339),
		Keep: ans.Handoff.Keep, Result: ans.Result}, nil
}

// readSecretFiles reads each secret argument (one line of its file or stdin), checked by its declaration.
func readSecretFiles(d Deps, a *ExtOpArgs) error {
	for _, k := range sortedNames(a.SecretFiles) {
		src := a.SecretFiles[k]
		var data []byte
		var err error
		if src == "-" {
			if d.Env == nil {
				return BadRequest("--secret %s=-: no standard input", k)
			}
			data, err = io.ReadAll(io.LimitReader(d.Env.In, ext.OpArgMaxLen+2))
		} else {
			data, err = d.S.FS.ReadFileLimit(src, ext.OpArgMaxLen+2) // an op argument may end with a line end
		}
		if errors.Is(err, sys.ErrTooLarge) {
			return BadRequest("--secret %s: %s is longer than %d bytes", k, src, ext.OpArgMaxLen)
		}
		if err != nil {
			return BadRequest("--secret %s: cannot be read", k)
		}
		a.Values[k] = strings.TrimRight(string(data), "\r\n")
		secret.Wipe(data)
	}
	return nil
}
