package ops

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
)

const marker = "NEVERECHOED"

const goodID = "0123456789abcdef"

func request(op string, change map[string]any) []byte {
	r := map[string]any{"v": 1, "id": goodID, "op": op, "args": map[string]any{},
		"actor": map[string]any{"session": "89abcdef", "login_at": now.Add(-time.Minute).Format(time.RFC3339)}}
	for k, v := range change {
		if v == nil {
			delete(r, k)
			continue
		}
		r[k] = v
	}
	line, _ := json.Marshal(r)
	return line
}

func TestParseRequestIsStrict(t *testing.T) {
	t.Parallel()
	fresh := now.Add(-time.Minute).Format(time.RFC3339)
	for _, tc := range []struct {
		name string
		line []byte
		kind Kind
		want string
		id   string
	}{
		{"an unknown field", request("standby.on", map[string]any{marker: 1}), KindBadRequest,
			"the request is not one JSON object of the helper's fields", ""},
		{"an unknown field of the actor", request("standby.on", map[string]any{"actor": map[string]any{"session": "89abcdef", "login_at": fresh, marker: 1}}),
			KindBadRequest, "the request is not one JSON object of the helper's fields", ""},
		{"two values", append(append(request("standby.on", nil), ' '), request("standby.off", nil)...), KindBadRequest,
			"the request is more than one value", ""},
		{"a long line", append(request("standby.on", nil), make([]byte, MaxRequest)...), KindBadRequest, "the request is too long", ""},
		{"not JSON", []byte(marker), KindBadRequest, "the request is not one JSON object of the helper's fields", ""},
		{"a key twice", append([]byte(`{"op":"`+marker+`",`), request("standby.on", nil)[1:]...), KindBadRequest,
			"the request is not one JSON object of the helper's fields", ""},
		{"a key in another case", []byte(strings.Replace(string(request("standby.on", nil)), `"op"`, `"OP"`, 1)), KindBadRequest,
			"the request is not one JSON object of the helper's fields", ""},
		{"an array", []byte(`["` + marker + `"]`), KindBadRequest, "the request is not one JSON object of the helper's fields", ""},
		{"a wrong type", request("standby.on", map[string]any{"v": "1"}), KindBadRequest, "the request is not one JSON object of the helper's fields", ""},
		{"no id", request("standby.on", map[string]any{"id": nil}), KindBadRequest, "the request's id is not 16 hex digits", ""},
		{"a bad id", request("standby.on", map[string]any{"id": marker + "0123456"}), KindBadRequest, "the request's id is not 16 hex digits", ""},
		{"an upper-case id", request("standby.on", map[string]any{"id": "0123456789ABCDEF"}), KindBadRequest, "the request's id is not 16 hex digits", ""},
		{"version 2", request("standby.on", map[string]any{"v": 2}), KindBadRequest, "the request's version is not 1", goodID},
		{"no version", request("standby.on", map[string]any{"v": nil}), KindBadRequest, "the request's version is not 1", goodID},
		{"an unknown operation", request(marker, nil), KindRefused, "no such operation", goodID},
		{"a bad session", request("standby.on", map[string]any{"actor": map[string]any{"session": marker, "login_at": fresh}}), KindBadRequest,
			"the request's session is not 8 hex digits", goodID},
		{"no session", request("standby.on", map[string]any{"actor": map[string]any{"login_at": fresh}}), KindBadRequest,
			"the request's session is not 8 hex digits", goodID},
		{"a bad login time", request("standby.on", map[string]any{"actor": map[string]any{"session": "89abcdef", "login_at": marker}}), KindBadRequest,
			"the request's login time is not RFC 3339", goodID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, op, _, err := ParseRequest(tc.line, Lookup)
			if err == nil {
				t.Fatalf("parsed: %+v %v", r, op)
			}
			if KindOf(err) != tc.kind || err.Error() != tc.want {
				t.Errorf("%s %q", KindOf(err), err)
			}
			if r.ID != tc.id {
				t.Errorf("the id %q, want %q", r.ID, tc.id)
			}
			if line := string(Fail(r.ID, err).Line()); strings.Contains(line, marker) {
				t.Errorf("the answer repeats the request: %s", line)
			}
		})
	}
}

// A release build has no test operation (the test build, tag aboxtesthooks, has it).
func TestATestOperationIsUnknownToARelease(t *testing.T) {
	t.Parallel()
	if _, hooked := Lookup("test.sensitive"); hooked {
		t.Skip("the test build")
	}
	if _, _, _, err := ParseRequest(request("test.sensitive", nil), Lookup); KindOf(err) != KindRefused || err.Error() != "no such operation" {
		t.Errorf("%v", err)
	}
}

func TestParseRequestReadsAGoodOne(t *testing.T) {
	t.Parallel()
	login := now.Add(-3 * time.Minute)
	line := request("standby.on", map[string]any{"args": map[string]any{"x": marker},
		"actor": map[string]any{"session": "89abcdef", "login_at": login.Format(time.RFC3339)}})
	r, op, at, err := ParseRequest(line, Lookup)
	if err != nil {
		t.Fatal(err)
	}
	if op != Must("standby.on") || r.ID != goodID || r.Actor.Session != "89abcdef" || !at.Equal(login) || string(r.Args) != `{"x":"`+marker+`"}` {
		t.Errorf("%+v %v %v", r, op.Name, at)
	}
}

func TestReadRequestReadsOneBoundedLine(t *testing.T) {
	t.Parallel()
	line, err := ReadRequest(strings.NewReader("{}\nsecond line\n"))
	if err != nil || string(line) != "{}" {
		t.Errorf("%q %v", line, err)
	}
	for name, in := range map[string]string{
		"no line feed": "{}",
		"nothing":      "",
	} {
		if _, err := ReadRequest(strings.NewReader(in)); err == nil || KindOf(err) != KindBadRequest || err.Error() != "no request line" {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, in := range map[string]string{
		"a byte past the bound": strings.Repeat("x", MaxRequest+1) + "\n",
		"far past the bound":    strings.Repeat("x", 3*MaxRequest) + "\n",
		"no line feed, long":    strings.Repeat("x", MaxRequest+1),
	} {
		if _, err := ReadRequest(strings.NewReader(in)); err == nil || err.Error() != "the request is too long" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if line, err := ReadRequest(strings.NewReader(strings.Repeat("x", MaxRequest) + "\n")); err != nil || len(line) != MaxRequest {
		t.Errorf("a line of MaxRequest bytes and its line feed: %d %v", len(line), err)
	}
}

func TestOnlyTheWebServerIsAnAllowedPeer(t *testing.T) {
	t.Parallel()
	for unit, want := range map[string]bool{
		"abox-web.service":           true,
		"abox-agentd.service":        false,
		"abox-opencode.service":      false,
		"abox-admin@1-2-3.service":   false,
		"abox-web.service.d":         false,
		"user@1000.service":          false,
		"":                           false,
		"session-4.scope":            false,
		"abox-workspace@0-1.service": false,
	} {
		if AllowedPeer(unit) != want {
			t.Errorf("%q: %v", unit, !want)
		}
	}
}

func webWorld(t *testing.T, loginAgo time.Duration) (Deps, Request) {
	t.Helper()
	d, _ := world(t)
	r := Request{V: 1, ID: goodID, Actor: RequestActor{Session: "89abcdef"}}
	return WebDeps(d, r, now.Add(-loginAgo)), r
}

func sensitiveOp(ran *bool) *Op {
	return &Op{Name: "local.sensitive", Write: true, Root: true, Sensitive: true, Timeout: time.Second, Decode: strict[NoArgs],
		Run: func(context.Context, Deps, any) (any, error) { *ran = true; return map[string]bool{"done": true}, nil }}
}

func TestWebDepsNameTheSession(t *testing.T) {
	t.Parallel()
	d, r := webWorld(t, time.Minute)
	if d.Actor.Via != ViaWeb || d.Actor.Session != "89abcdef" || d.Actor.User != "" || !d.Actor.LoginAt.Equal(now.Add(-time.Minute)) || d.Request != r.ID {
		t.Errorf("%+v %q", d.Actor, d.Request)
	}
}

// The web's Review of an answer's proposal: the request's actor.ask is read strictly, reaches the actor, and
// an operation no proposal names is refused to it, audited via "ask" with the session.
func TestAWebRequestMarkedAskIsAProposals(t *testing.T) {
	t.Parallel()
	line := request("standby.on", map[string]any{"actor": map[string]any{"session": "89abcdef", "login_at": now.Add(-time.Minute).Format(time.RFC3339), "ask": true}})
	r, op, login, err := ParseRequest(line, Lookup)
	if err != nil || !r.Actor.Ask {
		t.Fatalf("%+v %v", r, err)
	}
	d, _ := world(t)
	d = WebDeps(d, r, login)
	if !d.Actor.Ask || d.Actor.Via != ViaWeb || d.Actor.Session != "89abcdef" {
		t.Fatalf("%+v", d.Actor)
	}
	a := Handle(context.Background(), d, op, r)
	if a.OK || a.Error == nil || a.Error.Kind != KindRefused || a.Error.Detail != "standby.on is not a change an answer may propose" {
		t.Fatalf("%+v", a)
	}
	lines := auditLines(t, d)
	actor, _ := lines[0]["actor"].(map[string]any)
	if len(lines) != 1 || lines[0]["via"] != "ask" || lines[0]["outcome"] != "refused" || actor["session"] != "89abcdef" {
		t.Errorf("%+v", lines)
	}
	if _, _, _, err := ParseRequest(request("standby.on", map[string]any{"actor": map[string]any{"session": "89abcdef", "login_at": now.Format(time.RFC3339), "ask": "yes"}}), Lookup); KindOf(err) != KindBadRequest {
		t.Errorf("a mark that is not a boolean: %v", err)
	}
}

func TestASensitiveOperationNeedsAFreshLogin(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		ago  time.Duration
		kind Kind
	}{
		{FreshLogin + time.Second, KindFreshLogin},
		{FreshLogin, ""},
		{time.Minute, ""},
	} {
		d, r := webWorld(t, tc.ago)
		ran := false
		a := Handle(context.Background(), d, sensitiveOp(&ran), r)
		lines := auditLines(t, d)
		if tc.kind != "" {
			if a.OK || a.Error == nil || a.Error.Kind != tc.kind || ran || a.ID != goodID {
				t.Errorf("%v: %+v ran=%v", tc.ago, a, ran)
			}
			if a.Error.Detail != "local.sensitive needs a login of the last 10 minutes. Run abox web to open a fresh link" {
				t.Errorf("%q", a.Error.Detail)
			}
			if len(lines) != 1 || lines[0]["outcome"] != "refused" || lines[0]["via"] != "web" || lines[0]["id"] != goodID {
				t.Errorf("the audit: %v", lines)
			}
			continue
		}
		if !a.OK || a.Error != nil || !ran {
			t.Errorf("%v: %+v ran=%v", tc.ago, a, ran)
		}
		actor, _ := lines[0]["actor"].(map[string]any)
		if len(lines) != 1 || lines[0]["outcome"] != "ok" || actor["session"] != "89abcdef" || actor["user"] != nil {
			t.Errorf("the audit: %v", lines)
		}
	}
}

func TestAnOperationThatIsNotSensitiveTakesAnOldLogin(t *testing.T) {
	t.Parallel()
	d, r := webWorld(t, 7*time.Hour)
	if a := Handle(context.Background(), d, Must("standby.on"), r); !a.OK {
		t.Fatalf("%+v", a)
	}
	since := StandbySince(d.S.FS, d.P.Paused)
	if line := string(Handle(context.Background(), d, Must("standby.off"), r).Line()); line != `{"id":"`+goodID+`","ok":true,"result":{"standby":false,"file":"`+d.P.Paused+`","since":"`+since+`"}}` {
		t.Errorf("%s", line)
	}
}

func TestALoginInTheFutureIsABadRequest(t *testing.T) {
	t.Parallel()
	d, r := webWorld(t, -2*time.Minute)
	a := Handle(context.Background(), d, Must("standby.on"), r)
	if a.OK || a.Error.Kind != KindBadRequest || a.Error.Detail != "the request's login time is in the future" {
		t.Errorf("%+v", a)
	}
	if lines := auditLines(t, d); len(lines) != 1 || lines[0]["outcome"] != "refused" || lines[0]["op"] != "standby.on" {
		t.Errorf("a write refused before it ran is audited: %v", lines)
	}
	// up to a minute of skew is tolerated
	d, r = webWorld(t, -30*time.Second)
	if a := Handle(context.Background(), d, Must("standby.on"), r); !a.OK {
		t.Errorf("%+v", a)
	}
}

// Audited for a write and not for a read; the arguments are never repeated.
func TestArgumentsThatDoNotFitAreRefusedBeforeTheOperationRuns(t *testing.T) {
	t.Parallel()
	d, r := webWorld(t, time.Minute)
	r.Args = json.RawMessage(`{"` + marker + `":"` + marker + `"}`)
	a := Handle(context.Background(), d, Must("standby.on"), r)
	if a.OK || a.Error.Kind != KindBadRequest || strings.Contains(string(a.Line()), marker) {
		t.Errorf("%s", a.Line())
	}
	if _, err := d.S.FS.Stat(d.P.Paused); err == nil {
		t.Error("the operation ran")
	}
	lines := auditLines(t, d)
	if len(lines) != 1 || lines[0]["outcome"] != "refused" || strings.Contains(lines[0]["detail"].(string), marker) {
		t.Errorf("the audit: %v", lines)
	}
	d2, r2 := webWorld(t, time.Minute)
	r2.Args = json.RawMessage(`{"limit":"many"}`)
	if a := Handle(context.Background(), d2, Must("audit.list"), r2); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("%+v", a)
	}
	if _, err := d2.S.FS.Stat(AuditPath(d2.P)); err == nil {
		t.Error("a read was audited")
	}
}

func TestAnswers(t *testing.T) {
	t.Parallel()
	if line := string(Fail(goodID, errors.New("disk full")).Line()); line != `{"id":"`+goodID+`","ok":false,"error":{"kind":"failed","detail":"disk full"}}` {
		t.Error(line)
	}
	if line := string(Fail("", Refused("only the web server may ask")).Line()); line != `{"id":"","ok":false,"error":{"kind":"refused","detail":"only the web server may ask"}}` {
		t.Error(line)
	}
	if line := string((Answer{ID: goodID, OK: true, Result: func() {}}).Line()); line != `{"id":"`+goodID+`","ok":false,"error":{"kind":"failed","detail":"the result could not be written"}}` {
		t.Error(line)
	}
	// an apply that failed only in extensions keeps their ids in its answer (the core applied the configuration)
	failed := &apply.ExtensionsFailed{Failures: []apply.ExtensionFailure{{ID: "hello", Err: errors.New("unit failed")}}}
	a := Fail(goodID, &Error{Kind: KindFailed, Detail: "applied, but hello failed", Err: failed})
	if line := string(a.Line()); !strings.Contains(line, `"extensions_failed":["hello"]`) {
		t.Error(line)
	}
}

// An operation that outlasts its Timeout is ended by its context's deadline and audited, not left to the helper unit's
// RuntimeMaxSec, which kills it unaudited.
func TestAnOperationEndsAtItsTimeoutAndIsAudited(t *testing.T) {
	t.Parallel()
	d, r := webWorld(t, time.Minute)
	slow := &Op{Name: "local.slow", Write: true, Root: true, Timeout: 50 * time.Millisecond, Decode: strict[NoArgs],
		Run: func(ctx context.Context, _ Deps, _ any) (any, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(5 * time.Second):
				return map[string]bool{"done": true}, nil
			}
		}}
	start := time.Now()
	a := Handle(context.Background(), d, slow, r)
	if a.OK || a.Error == nil || a.Error.Kind != KindFailed || time.Since(start) > 2*time.Second {
		t.Fatalf("%+v after %v", a, time.Since(start))
	}
	if lines := auditLines(t, d); len(lines) != 1 || lines[0]["op"] != "local.slow" || lines[0]["outcome"] != "failed" {
		t.Errorf("the audit: %v", lines)
	}
}
