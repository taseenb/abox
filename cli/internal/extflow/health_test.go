package extflow

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// `ext status` asks /health of every provided contract on the provider's socket (github's two).
func TestStatusAsksEveryProvidedContractOnItsEndpoint(t *testing.T) {
	sock := filepath.Join(contracttest.ShortDir(t), "e.sock")
	var asked []string
	healthDial = func(ctx context.Context, _, addr string) (net.Conn, error) {
		asked = append(asked, addr)
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}
	t.Cleanup(func() { healthDial = nil })
	v := &View{P: box.Paths{Root: "/r"}}
	m := &ext.Manifest{ID: "ext-a", Services: map[string]ext.Service{"s": {Timeout: 2}},
		Provides: map[string]ext.Provide{"repo-host@1": {Service: "s"}, "trigger@1": {Service: "s"}}}
	const trigger, repoHost = "GET /health on /r/run/abox-svc/trigger-1/ext-a.sock", "GET /health on /r/run/abox-svc/repo-host-1/ext-a.sock"

	got := v.health(context.Background(), nil, m, nil, nil)
	if got.OK || got.Check != repoHost+", "+trigger || got.Detail != repoHost+": no answer; "+trigger+": no answer" {
		t.Fatalf("provider down: %+v", *got)
	}
	contracttest.Serve(t, sock, &contracttest.RepoHostFake{})
	got = v.health(context.Background(), nil, m, nil, nil)
	if !got.OK || got.Check != repoHost+", "+trigger || got.Detail != "" {
		t.Fatalf("provider up: %+v", *got)
	}
	if want := []string{"/r/run/abox-svc/repo-host-1/ext-a.sock", "/r/run/abox-svc/trigger-1/ext-a.sock"}; len(asked) != 4 ||
		asked[0] != want[0] || asked[1] != want[1] || asked[2] != want[0] || asked[3] != want[1] {
		t.Fatalf("asked %q, want both sockets twice", asked)
	}
	// its provider at rest (a harness's service that starts on use): said, not asked, which would start it
	got = v.health(context.Background(), nil, m, nil, map[string]bool{m.ProviderUnit("trigger@1"): true})
	if !got.OK || !got.Idle || got.Check != repoHost+", "+trigger || got.Detail != "not asked: idle (starts on use)" || len(asked) != 4 {
		t.Fatalf("provider idle: %+v, asked %q", *got, asked)
	}
}

// A URL provider's health: GET URL/health, its port the options'; 2xx-3xx is healthy.
func TestStatusAsksAURLProvidersHealthOnItsURL(t *testing.T) {
	code := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			code = http.StatusNotFound
		}
		w.WriteHeader(code)
	}))
	u, _ := url.Parse(srv.URL)
	options := map[string]any{"ports": map[string]any{"api": u.Port()}}
	m := &ext.Manifest{ID: "hindsight", Services: map[string]ext.Service{"s": {Timeout: 2}},
		Provides: map[string]ext.Provide{"memory@1": {Service: "s", URL: "http://127.0.0.1:{{options.ports.api}}"}}}
	v := &View{}
	check := "GET " + srv.URL + "/health"
	if got := v.health(context.Background(), sys.NetHTTP{}, m, options, nil); !got.OK || got.Check != check {
		t.Fatalf("up: %+v", *got)
	}
	code = http.StatusServiceUnavailable
	if got := v.health(context.Background(), sys.NetHTTP{}, m, options, nil); got.OK || got.Detail != "HTTP 503" {
		t.Fatalf("503: %+v", *got)
	}
	srv.Close()
	if got := v.health(context.Background(), sys.NetHTTP{}, m, options, nil); got.OK || got.Detail != "no answer" || got.Check != check {
		t.Fatalf("down: %+v", *got)
	}
}
