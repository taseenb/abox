package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/sys"
)

// accessOf asks the access endpoint of slug and decodes a 200's answer.
func (r *rig) accessOf(slug string, change bool) (int, AccessAnswer, string) {
	r.t.Helper()
	path := box.GatewayAccessPath + slug
	if change {
		path += "?change=1"
	}
	status, body, _ := r.call("GET", path, testUser, testSecret, "")
	var a AccessAnswer
	if status == http.StatusOK {
		if err := json.Unmarshal([]byte(body), &a); err != nil {
			r.t.Fatalf("%s: %q is not the access answer", path, body)
		}
	}
	return status, a, body
}

func TestTheAccessEndpoint(t *testing.T) {
	r := newRig(t, contracttest.FakePassword, "")
	ok := sys.AccessVerdict{OK: true}
	if status, a, body := r.accessOf(testSlug, true); status != http.StatusOK || !reflect.DeepEqual(a, AccessAnswer{Push: ok, Change: &ok,
		Login: contracttest.FakeLogin, Kind: "classic", Credential: "The box's token"}) {
		t.Fatalf("access: %d %q", status, body)
	}
	if status, a, body := r.accessOf(testSlug, false); status != http.StatusOK || a.Change != nil || !a.Push.OK || strings.Contains(body, `"change"`) {
		t.Fatalf("access without change: %d %q", status, body)
	}
	// acme/api is configured, and the host's credential cannot push there
	if status, a, body := r.accessOf("acme/api", true); status != http.StatusOK || a.Push.OK || a.Push.Why == "" {
		t.Fatalf("no push: %d %q", status, body)
	}
	// a host error: its words, kind, hint and retry, for the push to say why
	r.host.SlugErrors = map[string]contracttest.FakeError{testSlug: {Kind: "rate", Error: "the rate limit is spent", Hint: "Wait until 10:42.", RetryAfter: 60}}
	status, _, body := r.accessOf(testSlug, true)
	var e AccessError
	if status != http.StatusBadGateway || json.Unmarshal([]byte(body), &e) != nil ||
		!reflect.DeepEqual(e, AccessError{Error: "the rate limit is spent", Kind: "rate", Hint: "Wait until 10:42.", RetryAfter: 60}) {
		t.Fatalf("a host error: %d %q", status, body)
	}
	r.host.SlugErrors = nil
	// the access read failed (not a host without it): the failure, never repo's can_push in its place
	r.host.Errors = map[string]contracttest.FakeError{"/repo/access": {Kind: "transient", Error: "the repository host did not answer"}}
	if status, _, body := r.accessOf(testSlug, true); status != http.StatusBadGateway || !strings.Contains(body, "did not answer") {
		t.Fatalf("a failed access read answered from repo's can_push: %d %q", status, body)
	}
	r.host.Errors = nil
	// a host without the access read (404): repo's can_push
	r.host.NoAccess = true
	notChecked := sys.AccessVerdict{OK: true, Why: "not checked"}
	if status, a, body := r.accessOf(testSlug, true); status != http.StatusOK || !reflect.DeepEqual(a, AccessAnswer{Push: ok, Change: &notChecked}) {
		t.Fatalf("a host without access: %d %q", status, body)
	}
	r.host.Repos[0].CanPush = false
	if status, a, body := r.accessOf(testSlug, true); status != http.StatusOK || a.Push.OK || a.Change == nil || a.Change.OK ||
		a.Push.Why != "The box's credential cannot push to acme/web." {
		t.Fatalf("a host without access, no push: %d %q", status, body)
	}
	// refused as every route: an unconfigured slug, another method, no secret, another uid
	if status, _, body := r.accessOf("other/repo", true); status != http.StatusNotFound || body != "other/repo is not one of the box's repositories. From your computer, run abox repos add other/repo.\n" {
		t.Fatalf("an unconfigured slug: %d %q", status, body)
	}
	for _, bad := range []string{"acme", "acme/web/x", "../web", "acme/"} {
		// not a slug: a plain 404, never the advice to add it as a repository
		if status, body, _ := r.call("GET", box.GatewayAccessPath+bad, testUser, testSecret, ""); status != http.StatusNotFound ||
			strings.Contains(body, "abox repos add") {
			t.Errorf("%s: %d %q", bad, status, body)
		}
	}
	if status, _, _ := r.call("POST", box.GatewayAccessPath+testSlug, testUser, testSecret, ""); status != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", status)
	}
	if status, _, _ := r.call("GET", box.GatewayAccessPath+testSlug, "", "", ""); status != http.StatusUnauthorized {
		t.Fatalf("no secret: %d", status)
	}
	if status, _, _ := r.call("GET", box.GatewayAccessPath+testSlug, testUser, "wrong", ""); status != http.StatusForbidden {
		t.Fatalf("a wrong secret: %d", status)
	}
	r.uid.Store(1002)
	if status, _, _ := r.call("GET", box.GatewayAccessPath+testSlug, testUser, testSecret, ""); status != http.StatusForbidden {
		t.Fatalf("another uid: %d", status)
	}
	audit := r.audit.String()
	for _, want := range []string{`"op":"access","repository":"acme/web","change":true,"outcome":"ok"`, `"outcome":"no-push"`,
		`"outcome":"failed","reason":"Wait until 10:42."`, `"outcome":"failed","reason":"the repository host did not answer"`} {
		if !strings.Contains(audit, want) {
			t.Errorf("the audit has no %s:\n%s", want, audit)
		}
	}
	if n := strings.Count(audit, `"op":"access"`); n != 7 {
		t.Errorf("%d access lines, want one per answer (7):\n%s", n, audit)
	}
	r.noLeak(contracttest.FakePassword)
}

// The lines' names: the host's when plain, else the neutral ones.
func TestTheLinesNamesArePlain(t *testing.T) {
	for _, c := range []struct{ title, change, wantTitle, wantChange string }{
		{"GitHub", "pull request", "GitHub", "pull request"},
		{"", "", "the repo host", "change"},
		{"Git\nHub", "merge request\x1b", "the repo host", "change"},
		{"a [link](x)", " change", "the repo host", "change"},
	} {
		s := &Server{cfg: Config{Names: func(context.Context) (string, string) { return c.title, c.change }}}
		if title, change := s.names(context.Background()); title != c.wantTitle || change != c.wantChange {
			t.Errorf("%q %q: %q %q", c.title, c.change, title, change)
		}
	}
	if title, change := (&Server{}).names(context.Background()); title != "the repo host" || change != "change" {
		t.Errorf("no names: %q %q", title, change)
	}
	if got := sentence("the repo host"); got != "The repo host" {
		t.Errorf("sentence: %q", got)
	}
}
