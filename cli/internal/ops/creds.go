package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/creds"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
)

// No operation prompts: the CLI's face reads a missing value itself, the web's request carries it.

// probeTimeout is sys.RunProbe's 10 minutes plus what runs around it.
const probeTimeout = 11 * time.Minute

func init() {
	register(
		&Op{Name: "auth.status", Root: true, Timeout: time.Minute, Decode: strict[NoArgs], Run: typed(authStatus)},
		&Op{Name: "auth.test", Root: true, Timeout: probeTimeout, Decode: strict[AuthTestArgs], Run: typed(authTest)},
		&Op{Name: "auth.set", Write: true, Root: true, Sensitive: true, Timeout: probeTimeout, Decode: strict[SetArgs],
			Run: typed(authSet), AuditArgs: setAudit},
		&Op{Name: "provider.list", Root: true, Timeout: time.Minute, Decode: strict[NoArgs], Run: typed(providerList)},
		&Op{Name: "provider.test", Root: true, Timeout: probeTimeout, Decode: strict[ProviderArgs], Run: typed(providerTest)},
		&Op{Name: "provider.login", Write: true, Root: true, Sensitive: true, Subscription: true, Timeout: probeTimeout, Decode: strict[LoginArgs],
			Run: typed(providerLogin), AuditArgs: loginAudit},
		&Op{Name: "provider.logout", Write: true, Root: true, Sensitive: true, Timeout: 5 * time.Minute, Decode: strict[ProviderArgs],
			Run: typed(providerLogout), AuditArgs: providerAudit},
		&Op{Name: "model.show", Root: true, Timeout: time.Minute, Decode: strict[ModelShowArgs], Run: typed(modelShow)},
		&Op{Name: "model.set", Write: true, Root: true, Plan: true, Proposed: true, Timeout: probeTimeout, Decode: strict[ModelSetArgs],
			Run: typed(modelSet), AuditArgs: modelAudit},
		// three harness questions of at most a minute each
		&Op{Name: "catalog.models", Root: true, Timeout: 4 * time.Minute, AnswerMax: catalogAnswerMax, Decode: strict[CatalogArgs],
			Run: typed(catalogModels)},
	)
}

func (d Deps) env() *flow.Env {
	e := d.Env
	if e == nil {
		e = &flow.Env{Session: d.S, IsRoot: func() bool { return true }}
	}
	if d.Actor.Via == ViaWeb {
		return quietEnv(e)
	}
	return e
}

// quietEnv is e for the web: nothing to print or read, nobody to ask.
func quietEnv(e *flow.Env) *flow.Env {
	q := *e
	q.In = strings.NewReader("")
	q.Out, q.Err, q.TermOut, q.TermErr = io.Discard, io.Discard, io.Discard, io.Discard
	q.InTTY, q.OutTTY, q.ErrTTY = false, false, false
	q.Prompt = sys.NoPrompt{}
	return &q
}

func credsWorld(ctx context.Context, d Deps) (*creds.World, error) {
	w, err := creds.Open(ctx, d.env())
	if err != nil {
		return nil, err
	}
	w.RecordProbes()
	return w, nil
}

// locked runs a write under the apply lock (none while /etc/abox does not exist yet).
func locked(ctx context.Context, d Deps, w *creds.World, run func() error) error {
	if _, err := d.S.FS.Stat(d.P.Etc); errors.Is(err, fs.ErrNotExist) {
		return run()
	}
	lock, err := sys.AcquireApplyLock(ctx, d.P.Etc, d.S.Getenv, engine.ApplyLockWait)
	if err != nil {
		return Conflict("%v", err)
	}
	defer lock.Release()
	w.Locked()
	return run()
}

// credsError keeps err for the CLI and gives the web a kind.
func credsError(err error, silent string) error {
	if err == nil {
		return nil
	}
	var own *Error
	if errors.As(err, &own) {
		return err // the operation's own (the lock's conflict)
	}
	var usage *flow.UsageError
	var exit *flow.ExitError
	switch {
	case errors.As(err, &usage):
		return &Error{Kind: KindBadRequest, Detail: usage.Msg, Err: err}
	case errors.As(err, &exit):
		detail := exit.Error()
		if detail == "" {
			detail = silent
		}
		return &Error{Kind: KindFailed, Detail: detail, Err: err}
	}
	return &Error{Kind: KindRefused, Detail: err.Error(), Err: err}
}

func probeOf(w *creds.World, name string) *box.ProbeRecord {
	if r, ok := w.LastProbe(name); ok {
		return &r
	}
	return nil
}

func oneLine(field string, s Secret) error {
	if !s.Given() || s.Len() == 0 {
		return BadRequest("%s is required", field)
	}
	if problem := s.LineProblem(64 << 10); problem != "" {
		return BadRequest("%s is not one line of text (%s)", field, problem)
	}
	return nil
}

type AuthView struct {
	Credentials []AuthCredential `json:"credentials"`
	KeyMode     string           `json:"key_mode,omitempty"`
	Now         time.Time        `json:"-"`
}

type AuthCredential struct {
	creds.Credential
	Probe        *box.ProbeRecord `json:"probe,omitempty"`
	NotConnected string           `json:"not_connected,omitempty"` // its extension's connect command (engine.NotConnected): a state
}

func authStatus(ctx context.Context, d Deps, _ NoArgs) (*AuthView, error) {
	w, err := credsWorld(ctx, d)
	if err != nil {
		return nil, err
	}
	s := w.Status()
	v := &AuthView{Credentials: []AuthCredential{}, KeyMode: s.KeyMode, Now: d.S.Now()}
	for _, c := range s.Credentials {
		probe := probeOf(w, c.Name)
		if probe == nil && c.Owner != "" {
			// the repo host's probe is kept under its provider's id
			probe = probeOf(w, c.Owner)
		}
		row := AuthCredential{Credential: c, Probe: probe}
		if !c.Sealed && c.NotUsed == "" && c.Owner != "" {
			row.NotConnected = engine.NotConnected(d.S.FS, d.P, apply.ProviderConfig(d.S.FS, d.S.Getenv, d.P, nil, nil), c.Owner)
		}
		v.Credentials = append(v.Credentials, row)
	}
	return v, nil
}

// AuthTestArgs: ID "" means every installed extension that declares an op named test.
type AuthTestArgs struct {
	ID string `json:"id"`
}

// TestOp: the op an extension declares to test its own credentials (a plain read).
const TestOp = ext.TestOp

// ExtTested: auth.test's answer, each extension's test op's result.
type ExtTested struct {
	OK      bool                  `json:"ok"`
	Results map[string]ExtTestRow `json:"results"`
}

type ExtTestRow struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
	// NotConnected: the command that connects the extension, whose used credential is sealed by its op and is not
	// yet (engine.NotConnected): its test is not run, and it is not a refusal.
	NotConnected string `json:"not_connected,omitempty"`
}

// ResultError: the error an op's result carries ({"error": "..."}: a refusal), "" when it has none.
func ResultError(result any) string {
	var data []byte
	switch r := result.(type) {
	case json.RawMessage:
		data = r
	default:
		data, _ = json.Marshal(r)
	}
	var v struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(data, &v) != nil || v.Error == nil {
		return ""
	}
	if s, ok := v.Error.(string); ok {
		return s
	}
	return fmt.Sprint(v.Error)
}

// TestedExtensions: the installed extensions whose consented manifest declares an op named test, sorted.
func TestedExtensions(files sys.FS, p box.Paths) []string {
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
	for _, id := range state.IDs() {
		if m := InstalledManifest(files, p, id); m != nil {
			if _, ok := m.Ops[TestOp]; ok {
				ids = append(ids, id)
			}
		}
	}
	sort.Strings(ids)
	return ids
}

func authTest(ctx context.Context, d Deps, a AuthTestArgs) (*ExtTested, error) {
	ids := TestedExtensions(d.S.FS, d.P)
	if a.ID != "" {
		if !ext.IsID(a.ID) {
			return nil, BadRequest("id is not an extension's id")
		}
		if !slices.Contains(ids, a.ID) {
			return nil, BadRequest("extension %s is not installed or declares no op named %s", a.ID, TestOp)
		}
		ids = []string{a.ID}
	}
	t := &ExtTested{OK: true, Results: map[string]ExtTestRow{}}
	lookup := LookupIn(d.S.FS, d.P)
	cfg := apply.ProviderConfig(d.S.FS, d.S.Getenv, d.P, nil, nil)
	for _, id := range ids {
		row := ExtTestRow{}
		if row.NotConnected = engine.NotConnected(d.S.FS, d.P, cfg, id); row.NotConnected != "" {
			t.OK = false
			t.Results[id] = row
			continue
		}
		op, ok := lookup(ext.OpName(id, TestOp))
		var res any
		var err error
		if !ok {
			err = fmt.Errorf("extension %s declares no op named %s", id, TestOp)
		} else if op.Write || op.Sensitive || op.Callback || op.Handoff != "" {
			err = fmt.Errorf("extension %s's op %s cannot be tested because it is not a plain read", id, TestOp)
		} else if args, derr := op.Decode(nil); derr != nil {
			err = derr
		} else {
			res, err = Do(ctx, d, op, args)
		}
		switch {
		case err != nil:
			row.Error = err.Error()
		default:
			row.Result, _ = res.(json.RawMessage)
			row.Error = ResultError(res)
			var said struct {
				OK *bool `json:"ok"`
			}
			_ = json.Unmarshal(row.Result, &said)
			row.OK = row.Error == "" && (said.OK == nil || *said.OK)
		}
		t.OK = t.OK && row.OK
		t.Results[id] = row
	}
	return t, nil
}

// SetArgs: the CLI's abox auth set NAME, its value from SecretFile or a hidden prompt.
type SetArgs struct {
	Name       string `json:"name"`
	SecretFile string `json:"-"`
}

func setAudit(args any) map[string]any {
	if a, ok := args.(SetArgs); ok && ext.IsCredentialName(a.Name) {
		return map[string]any{"name": a.Name}
	}
	return nil
}

type Sealed struct {
	Sealed    bool             `json:"sealed"`
	Probe     *box.ProbeRecord `json:"probe,omitempty"`
	Restarted []string         `json:"restarted"`
}

func authSet(ctx context.Context, d Deps, a SetArgs) (*Sealed, error) {
	if d.Actor.Via == ViaWeb {
		return nil, Refused("auth.set is for the CLI only. An extension's page must ask its own ops")
	}
	if !ext.IsCredentialName(a.Name) {
		return nil, BadRequest("name is not a credential's name")
	}
	w, err := credsWorld(ctx, d)
	if err != nil {
		return nil, err
	}
	err = locked(ctx, d, w, func() error { return w.Set(a.Name, a.SecretFile) })
	res := &Sealed{Sealed: w.Store().Has(a.Name), Probe: probeOf(w, a.Name), Restarted: w.Restarted()}
	return res, credsError(err, "the credential was not sealed")
}

type Tested struct {
	OK     bool                       `json:"ok"`
	Probes map[string]box.ProbeRecord `json:"probes"`
}

type ProviderView struct {
	Providers []ProviderEntry `json:"providers"`
}

type ProviderEntry struct {
	creds.Provider
	Testable bool             `json:"testable"`
	Probe    *box.ProbeRecord `json:"probe,omitempty"`
}

func providerList(ctx context.Context, d Deps, _ NoArgs) (*ProviderView, error) {
	w, err := credsWorld(ctx, d)
	if err != nil {
		return nil, err
	}
	v := &ProviderView{Providers: []ProviderEntry{}}
	for _, p := range w.Providers().Providers {
		e := ProviderEntry{Provider: p}
		e.Testable = w.Testable(p.ID)
		e.Probe = probeOf(w, p.Credential)
		v.Providers = append(v.Providers, e)
	}
	return v, nil
}

// ProviderArgs: ID "" means, for provider.test, each provider the configuration needs.
type ProviderArgs struct {
	ID string `json:"id"`
}

func providerAudit(args any) map[string]any {
	if a, ok := args.(ProviderArgs); ok && box.ValidProviderID(a.ID) {
		return map[string]any{"provider": a.ID}
	}
	return nil
}

func providerTest(ctx context.Context, d Deps, a ProviderArgs) (*Tested, error) {
	if a.ID != "" && !box.ValidProviderID(a.ID) {
		return nil, BadRequest("id is not a provider id")
	}
	w, err := credsWorld(ctx, d)
	if err != nil {
		return nil, err
	}
	ok, err := w.TestProviders(a.ID)
	t := &Tested{OK: ok && err == nil, Probes: map[string]box.ProbeRecord{}}
	ids := []string{a.ID}
	if a.ID == "" {
		ids = nil
		for _, p := range w.Providers().Providers {
			ids = append(ids, p.ID)
		}
	}
	for _, id := range ids {
		name := w.CredName(id)
		if r := probeOf(w, name); r != nil {
			t.Probes[name] = *r
		}
	}
	return t, credsError(err, "")
}

type LoginArgs struct {
	ID         string `json:"id"`
	Key        Secret `json:"key"`
	Test       bool   `json:"test"`
	SecretFile string `json:"-"`
}

func loginAudit(args any) map[string]any {
	if a, ok := args.(LoginArgs); ok && box.ValidProviderID(a.ID) {
		return map[string]any{"provider": a.ID, "test": a.Test}
	}
	return nil
}

type LoggedIn struct {
	Sealed    bool             `json:"sealed"`
	Probe     *box.ProbeRecord `json:"probe,omitempty"`
	Applied   bool             `json:"applied"`
	Restarted []string         `json:"restarted"`
}

func providerLogin(ctx context.Context, d Deps, a LoginArgs) (*LoggedIn, error) {
	if d.Actor.Via == ViaWeb || a.Key.Given() {
		if !box.ValidProviderID(a.ID) {
			return nil, BadRequest("id is not a provider id")
		}
		if err := oneLine("key", a.Key); err != nil {
			return nil, err
		}
	}
	w, err := credsWorld(ctx, d)
	if err != nil {
		return nil, err
	}
	if a.Key.Given() && box.ValidProviderID(a.ID) {
		w.Values(sys.SecretValue("provider_"+a.ID, a.Key.Secret))
		a.Key.Destroy()
	}
	err = locked(ctx, d, w, func() error { return w.Login(a.ID, a.SecretFile, a.Test) })
	res := &LoggedIn{Restarted: w.Restarted()}
	if box.ValidProviderID(a.ID) {
		name := w.CredName(a.ID)
		res.Sealed = w.Store().Has(name)
		res.Probe = probeOf(w, name)
	}
	_, res.Applied = w.Applied()
	return res, credsError(err, "the key was not sealed")
}

type Removed struct {
	Removed bool `json:"removed"`
}

func providerLogout(ctx context.Context, d Deps, a ProviderArgs) (*Removed, error) {
	w, err := credsWorld(ctx, d)
	if err != nil {
		return nil, err
	}
	err = locked(ctx, d, w, func() error { return w.Logout(a.ID) })
	return &Removed{Removed: err == nil}, credsError(err, "")
}

// catalogAnswerMax is the longest catalog answer the web server reads (the catalog is about 1.5 MB).
const catalogAnswerMax = 16 << 20

func AuthCredentialAge(r box.ProbeRecord, now time.Time) string {
	at, err := time.Parse(time.RFC3339, r.At)
	if err != nil {
		return ""
	}
	d := now.Sub(at)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return plural(int(d/time.Minute), "minute") + " ago"
	case d < 48*time.Hour:
		return plural(int(d/time.Hour), "hour") + " ago"
	}
	return plural(int(d/(24*time.Hour)), "day") + " ago"
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}
