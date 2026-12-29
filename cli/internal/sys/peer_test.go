package sys

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUnitOfCgroup(t *testing.T) {
	for text, want := range map[string]string{
		"0::/system.slice/abox-agentd.service\n":                                                    "abox-agentd.service",
		"0::/system.slice/abox-run-12-3.service/sub\n":                                              "abox-run-12-3.service",
		"0::/user.slice/user-1000.slice/session-3.scope\n":                                          "",
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/x.service\n":                    "user@1000.service",
		"12:pids:/system.slice/a.service\n1:name=systemd:/system.slice/abox-agentd.service\n0::/\n": "abox-agentd.service",
		"1:name=systemd:/system.slice/abox-clone-1-2.service\n":                                     "abox-clone-1-2.service",
		"": "",
	} {
		if got := UnitOfCgroup(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// peerRequest: a request from remote that came in on local (nil: no local address in its context).
func peerRequest(remote string, local net.Addr) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = remote
	if local != nil {
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, local))
	}
	return r
}

func TestRequestPeersReadsBothEnds(t *testing.T) {
	client, server, err := RequestPeers(peerRequest("127.0.0.1:40000", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}))
	if err != nil || client.String() != "127.0.0.1:40000" || server.String() != "127.0.0.1:8080" {
		t.Fatalf("%v %v %v", client, server, err)
	}
}

// A client address that is no address (a pipe's) is an error, even when the local address reads.
func TestRequestPeersRefusesAnUnreadableClientAddress(t *testing.T) {
	if _, _, err := RequestPeers(peerRequest("pipe", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080})); err == nil {
		t.Fatal("a client address \"pipe\" was read")
	}
}

// A request with no local address in its context is the "no local address" error, not a panic.
func TestRequestPeersRefusesARequestWithNoLocalAddress(t *testing.T) {
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("panicked: %v", p)
		}
	}()
	if _, _, err := RequestPeers(peerRequest("127.0.0.1:40000", nil)); err == nil || err.Error() != "no local address" {
		t.Fatalf("%v", err)
	}
}
