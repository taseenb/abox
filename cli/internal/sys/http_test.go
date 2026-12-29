package sys_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/secret"
)

func noSleep(context.Context, time.Duration) error { return nil }

func TestNetHTTPAnswersWithTheCodeAndTheBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("got %s with content-type %q", r.Method, r.Header.Get("Content-Type"))
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != "{}" {
			t.Errorf("body %q", body)
		}
		if ua := r.Header.Get("User-Agent"); !strings.HasPrefix(ua, "abox/") {
			t.Errorf("user agent %q", ua)
		}
		if r.Header.Get("Accept-Encoding") != "" {
			t.Errorf("asked for compression: %q (curl asked for none)", r.Header.Get("Accept-Encoding"))
		}
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	res, err := sys.NetHTTP{}.Do(context.Background(), sys.HTTPRequest{Method: http.MethodPut, URL: srv.URL + "/x",
		Header: map[string]string{"Content-Type": "application/json"}, Body: []byte("{}")})
	if err != nil || res.Code != 201 || string(res.Body) != `{"ok":true}` || !res.OK() {
		t.Fatalf("got %+v, %v", res, err)
	}
}

func TestOKIsCurlsFailRule(t *testing.T) {
	for code, ok := range map[int]bool{0: false, 200: true, 204: true, 301: true, 399: true, 400: false, 404: false, 500: false} {
		if (sys.HTTPResponse{Code: code}).OK() != ok {
			t.Errorf("OK(%d) = %v", code, !ok)
		}
	}
}

func TestARedirectIsTheAnswerUnlessFollowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/from" {
			http.Redirect(w, r, "/to", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("there"))
	}))
	defer srv.Close()
	res, err := sys.NetHTTP{}.Do(context.Background(), sys.HTTPRequest{URL: srv.URL + "/from"})
	if err != nil || res.Code != http.StatusFound {
		t.Fatalf("not followed: %+v, %v", res, err)
	}
	res, err = sys.NetHTTP{}.Do(context.Background(), sys.HTTPRequest{URL: srv.URL + "/from", Follow: true})
	if err != nil || res.Code != 200 || string(res.Body) != "there" {
		t.Fatalf("followed: %+v, %v", res, err)
	}
}

func TestRetriesAreCurlsTransientAnswers(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) < 3 {
			w.WriteHeader(503)
			return
		}
		_, _ = w.Write([]byte("done"))
	}))
	defer srv.Close()
	var waits []time.Duration
	h := sys.NetHTTP{Sleep: func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }}
	res, err := h.Do(context.Background(), sys.HTTPRequest{URL: srv.URL, Retries: 3})
	if err != nil || res.Code != 200 || n.Load() != 3 {
		t.Fatalf("got %+v, %v after %d attempts", res, err, n.Load())
	}
	if len(waits) != 2 || waits[0] != time.Second || waits[1] != 2*time.Second {
		t.Errorf("waits %v, want 1s then 2s", waits)
	}

	n.Store(0)
	if res, _ := (sys.NetHTTP{Sleep: noSleep}).Do(context.Background(), sys.HTTPRequest{URL: srv.URL}); res.Code != 503 || n.Load() != 1 {
		t.Errorf("without retries: %+v after %d", res, n.Load())
	}
	var m atomic.Int32
	nf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { m.Add(1); w.WriteHeader(404) }))
	defer nf.Close()
	if res, _ := (sys.NetHTTP{Sleep: noSleep}).Do(context.Background(), sys.HTTPRequest{URL: nf.URL, Retries: 3}); res.Code != 404 || m.Load() != 1 {
		t.Errorf("a 404 was retried: %+v after %d", res, m.Load())
	}
	n.Store(-10)
	if res, _ := (sys.NetHTTP{Sleep: noSleep}).Do(context.Background(), sys.HTTPRequest{URL: srv.URL, Retries: 2}); res.Code != 503 || n.Load() != -7 {
		t.Errorf("after the retries: %+v, %d attempts", res, n.Load()+10)
	}
}

func TestARefusedConnectionIsNotRetried(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	waits := 0
	h := sys.NetHTTP{Sleep: func(context.Context, time.Duration) error { waits++; return nil }}
	_, err = h.Do(context.Background(), sys.HTTPRequest{URL: "http://" + addr + "/health", Retries: 3})
	if err == nil || waits != 0 {
		t.Fatalf("err %v, %d waits", err, waits)
	}
	if !strings.HasPrefix(err.Error(), "GET http://"+addr+"/health: ") || strings.Count(err.Error(), "/health") != 1 {
		t.Errorf("the error says it twice or not at all: %v", err)
	}
}

func TestTheTimeoutBoundsEachAttemptAndIsRetried(t *testing.T) {
	var n atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		_, _ = w.Write([]byte("late but there"))
	}))
	defer srv.Close()
	defer close(release)
	res, err := (sys.NetHTTP{Sleep: noSleep}).Do(context.Background(), sys.HTTPRequest{URL: srv.URL, Timeout: 200 * time.Millisecond, Retries: 1})
	if err != nil || string(res.Body) != "late but there" {
		t.Fatalf("got %+v, %v", res, err)
	}
	n.Store(0)
	_, err = (sys.NetHTTP{Sleep: noSleep}).Do(context.Background(), sys.HTTPRequest{URL: srv.URL, Timeout: 200 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "no answer in time") {
		t.Fatalf("a timeout: %v", err)
	}
}

func TestTheContextEndsTheWaitBetweenAttempts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) }))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	res, err := sys.NetHTTP{}.Do(ctx, sys.HTTPRequest{URL: srv.URL, Retries: 3})
	if err == nil && res.Code == 502 {
		t.Fatal("a cancelled context still asked")
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Errorf("waited %v", time.Since(start))
	}
}

func TestTheBodyIsBounded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 100)))
	}))
	defer srv.Close()
	if res, err := (sys.NetHTTP{}).Do(context.Background(), sys.HTTPRequest{URL: srv.URL, MaxBody: 100}); err != nil || len(res.Body) != 100 {
		t.Fatalf("at the bound: %d, %v", len(res.Body), err)
	}
	if _, err := (sys.NetHTTP{}).Do(context.Background(), sys.HTTPRequest{URL: srv.URL, MaxBody: 99}); err == nil {
		t.Fatal("over the bound")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "download")
	if _, err := (sys.NetHTTP{}).Do(context.Background(), sys.HTTPRequest{URL: srv.URL, ToFile: file, MaxBody: 99}); err == nil {
		t.Fatal("a file over the bound")
	}
	if _, err := os.Lstat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file over the bound was left: %v", err)
	}
}

func TestToFileWritesOnlyASuccessfulAnswerPrivately(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			w.WriteHeader(404)
			_, _ = w.Write([]byte("not here"))
			return
		}
		_, _ = w.Write([]byte("payload"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "download")
	res, err := sys.NetHTTP{}.Do(context.Background(), sys.HTTPRequest{URL: srv.URL + "/f", ToFile: file})
	if err != nil || res.Code != 200 || res.Body != nil {
		t.Fatalf("got %+v, %v", res, err)
	}
	info, err := os.Lstat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file %v, %v", info, err)
	}
	if data, _ := os.ReadFile(file); string(data) != "payload" {
		t.Errorf("file holds %q", data)
	}
	// it must not exist already (a link planted at the name is never followed)
	if _, err := (sys.NetHTTP{}).Do(context.Background(), sys.HTTPRequest{URL: srv.URL + "/f", ToFile: file}); err == nil {
		t.Error("an existing file was written over")
	}
	other := filepath.Join(dir, "other")
	res, err = sys.NetHTTP{}.Do(context.Background(), sys.HTTPRequest{URL: srv.URL + "/missing", ToFile: other})
	if err != nil || res.Code != 404 || res.OK() {
		t.Fatalf("a 404: %+v, %v", res, err)
	}
	if _, err := os.Lstat(other); !errors.Is(err, os.ErrNotExist) {
		t.Error("a failed answer was written to the file")
	}
}

func TestTheBearerIsAHeaderAndNothingElse(t *testing.T) {
	const key = "sk-test-key-123"
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.WriteHeader(401)
	}))
	defer srv.Close()
	k := secret.FromString(key)
	res, err := sys.NetHTTP{}.Do(context.Background(), sys.HTTPRequest{URL: srv.URL + "/models", Bearer: k})
	if err != nil || res.Code != 401 || got != "Bearer "+key {
		t.Fatalf("got %+v, %v, header %q", res, err, got)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	_ = ln.Close()
	_, err = sys.NetHTTP{}.Do(context.Background(), sys.HTTPRequest{URL: "http://" + addr + "/models", Bearer: k})
	if err == nil || strings.Contains(err.Error(), key) {
		t.Fatalf("the error: %v", err)
	}
	if strings.Contains(strings.Join(sys.StubArgs(sys.HTTPRequest{URL: "u", Bearer: k}), " "), key) {
		t.Fatal("the key is in the stub's arguments")
	}
}

func TestTLSWithTheGivenRoots(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("secure")) }))
	defer srv.Close()
	if _, err := (sys.NetHTTP{}).Do(context.Background(), sys.HTTPRequest{URL: srv.URL}); err == nil {
		t.Fatal("a certificate the system does not trust was accepted")
	}
	res, err := sys.NetHTTP{Transport: srv.Client().Transport}.Do(context.Background(), sys.HTTPRequest{URL: srv.URL})
	if err != nil || string(res.Body) != "secure" {
		t.Fatalf("got %+v, %v", res, err)
	}
}

func TestStubHTTPSpeaksThroughTheRunner(t *testing.T) {
	r := &systest.FakeRunner{}
	r.On(sys.StubHTTPProgram, "POST", "https://p.test/chat").Prints("429\n{\"error\":\"later\"}")
	r.On(sys.StubHTTPProgram, "GET", "http://127.0.0.1:8888/health").Prints("200\n")
	r.On(sys.StubHTTPProgram, "GET", "http://127.0.0.1:9/down").Exits(7)
	r.On(sys.StubHTTPProgram, "GET", "http://127.0.0.1:9/odd").Prints("no code")
	s := sys.StubHTTP{Runner: r}
	ctx := context.Background()
	res, err := s.Do(ctx, sys.HTTPRequest{Method: "POST", URL: "https://p.test/chat", Bearer: secret.FromString("k"), Body: []byte(`{"m":1}`),
		Timeout: 1500 * time.Millisecond, Retries: 3, Follow: true})
	if err != nil || res.Code != 429 || string(res.Body) != `{"error":"later"}` {
		t.Fatalf("got %+v, %v", res, err)
	}
	rec := r.Recorded()
	if got := rec[0].Cmd.Describe(); got != "abox-test-http POST https://p.test/chat --max-time 2 --bearer --follow --retry 3" {
		t.Errorf("command %q", got)
	}
	if rec[0].Stdin.Text() != `{"m":1}` {
		t.Errorf("stdin %q", rec[0].Stdin.Text())
	}
	if res, err := s.Do(ctx, sys.HTTPRequest{URL: "http://127.0.0.1:8888/health"}); err != nil || res.Code != 200 || len(res.Body) != 0 {
		t.Errorf("health: %+v, %v", res, err)
	}
	if _, err := s.Do(ctx, sys.HTTPRequest{URL: "http://127.0.0.1:9/down"}); err == nil {
		t.Error("an exit 7 is an answer")
	}
	if _, err := s.Do(ctx, sys.HTTPRequest{URL: "http://127.0.0.1:9/odd"}); err == nil {
		t.Error("no status code is an answer")
	}
	if _, err := s.Do(ctx, sys.HTTPRequest{URL: "http://127.0.0.1:9/nothing-scripted"}); err == nil {
		t.Error("a request the runner refused is an answer")
	}
}

func TestStubHTTPWritesTheFile(t *testing.T) {
	r := &systest.FakeRunner{}
	r.On(sys.StubHTTPProgram, "GET", "https://x.test/f").Prints("200\nfile bytes")
	file := filepath.Join(t.TempDir(), "download")
	res, err := sys.StubHTTP{Runner: r}.Do(context.Background(), sys.HTTPRequest{URL: "https://x.test/f", ToFile: file})
	if data, _ := os.ReadFile(file); err != nil || res.Code != 200 || string(data) != "file bytes" {
		t.Fatalf("got %+v, %v, %q", res, err, data)
	}
}

func TestNewHTTPNeverReachesTheNetworkUnderTest(t *testing.T) {
	if _, ok := sys.NewHTTP(func(k string) string { return map[string]string{"ABOX_TEST": "1"}[k] }).(sys.StubViaRunner); !ok {
		t.Error("ABOX_TEST=1 is not the stub")
	}
	if _, ok := sys.NewHTTP(func(string) string { return "" }).(sys.NetHTTP); !ok {
		t.Error("the real thing is not the network")
	}
	if _, err := (sys.Session{}).Web().Do(context.Background(), sys.HTTPRequest{URL: "http://127.0.0.1/"}); err == nil {
		t.Error("a session with no HTTP made a request")
	}
	// the stub goes through the Runner the session has when it asks, wrapped or replaced after the session was made
	r := &systest.FakeRunner{}
	r.On(sys.StubHTTPProgram, "GET").Prints("204\n")
	s := sys.Session{HTTP: sys.StubViaRunner{}, Runner: &systest.FakeRunner{}}
	s.Runner = r
	if res, err := s.Web().Do(context.Background(), sys.HTTPRequest{URL: "http://127.0.0.1/x"}); err != nil || res.Code != 204 {
		t.Errorf("through the session's runner: %+v, %v", res, err)
	}
	if _, err := (sys.StubViaRunner{}).Do(context.Background(), sys.HTTPRequest{URL: "u"}); err == nil {
		t.Error("StubViaRunner answered outside Session.Web")
	}
	stop, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (sys.HTTPStopAfter{HTTP: s.Web(), Stop: stop}).Do(context.Background(), sys.HTTPRequest{URL: "http://127.0.0.1/x"}); !errors.Is(err, sys.ErrInterrupted) {
		t.Errorf("a request after the stop: %v", err)
	}
}

func TestHTTPStopAfterAbandonsARequestInFlight(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	stop, signal := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, signal)
	start := time.Now()
	_, err := sys.HTTPStopAfter{HTTP: sys.NetHTTP{}, Stop: stop}.Do(context.Background(), sys.HTTPRequest{URL: srv.URL, Timeout: time.Minute})
	if !errors.Is(err, sys.ErrInterrupted) || time.Since(start) > 5*time.Second {
		t.Fatalf("after %v: %v", time.Since(start), err)
	}
	if _, err := (sys.HTTPStopAfter{HTTP: sys.NetHTTP{}, Stop: stop}).Do(context.Background(), sys.HTTPRequest{URL: srv.URL}); !errors.Is(err, sys.ErrInterrupted) {
		t.Fatalf("a request after the signal: %v", err)
	}
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer ok.Close()
	if res, err := (sys.HTTPStopAfter{HTTP: sys.NetHTTP{}, Stop: context.Background()}).Do(context.Background(), sys.HTTPRequest{URL: ok.URL}); err != nil || res.Code != 204 {
		t.Fatalf("%+v, %v", res, err)
	}
}

// A request that carries a key never follows a redirect (Go keeps Authorization on a same-host redirect).
func TestABearerNeverFollowsARedirect(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path+" "+r.Header.Get("Authorization"))
		if r.URL.Path == "/from" {
			http.Redirect(w, r, "/to", http.StatusFound)
		}
	}))
	defer srv.Close()
	res, err := sys.NetHTTP{}.Do(context.Background(), sys.HTTPRequest{URL: srv.URL + "/from", Follow: true, Bearer: secret.FromString("k")})
	if err != nil || res.Code != http.StatusFound || len(got) != 1 {
		t.Fatalf("%+v %v %q", res, err, got)
	}
}

// A redirect from https never goes to plain http.
func TestAnHTTPSRedirectNeverDowngrades(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("plain")) }))
	defer plain.Close()
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/file", http.StatusFound)
	}))
	defer tls.Close()
	_, err := sys.NetHTTP{Transport: tls.Client().Transport}.Do(context.Background(), sys.HTTPRequest{URL: tls.URL + "/file", Follow: true})
	if err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("followed https to http: %v", err)
	}
}

func TestAFailedAnswersBodyIsSmall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		_, _ = w.Write([]byte(strings.Repeat("e", 2<<20)))
	}))
	defer srv.Close()
	res, err := sys.NetHTTP{}.Do(context.Background(), sys.HTTPRequest{URL: srv.URL, MaxBody: 512 << 20})
	if err != nil || res.Code != 404 || len(res.Body) > 1<<20 {
		t.Fatalf("%d bytes of a 404, %v", len(res.Body), err)
	}
}

type dnsFails struct{ n *int }

func (d dnsFails) RoundTrip(r *http.Request) (*http.Response, error) {
	*d.n++
	if *d.n < 3 {
		return nil, &net.DNSError{Err: "temporary failure in name resolution", Name: r.URL.Hostname(), IsTemporary: true}
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok")), Header: http.Header{}, Request: r}, nil
}

func TestANameThatDoesNotResolveIsRetried(t *testing.T) {
	n := 0
	res, err := sys.NetHTTP{Transport: dnsFails{&n}, Sleep: noSleep}.Do(context.Background(), sys.HTTPRequest{URL: "https://vendor.test/f", Retries: 3})
	if err != nil || res.Code != 200 || n != 3 {
		t.Fatalf("%+v %v after %d attempts", res, err, n)
	}
}

func TestASignalDuringTheBackoffIsTheInterrupt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer srv.Close()
	stop, signal := context.WithCancel(context.Background())
	h := sys.NetHTTP{Sleep: func(ctx context.Context, d time.Duration) error { signal(); <-ctx.Done(); return ctx.Err() }}
	_, err := sys.HTTPStopAfter{HTTP: h, Stop: stop}.Do(context.Background(), sys.HTTPRequest{URL: srv.URL, Retries: 3})
	if !errors.Is(err, sys.ErrInterrupted) {
		t.Fatalf("%v", err)
	}
}

func TestTheStubInsideHTTPStopAfterUsesTheSessionsRunner(t *testing.T) {
	r := &systest.FakeRunner{}
	r.On(sys.StubHTTPProgram, "GET").Prints("204\n")
	s := sys.Session{HTTP: sys.StubViaRunner{}, Runner: &systest.FakeRunner{}}
	s.HTTP = s.StopHTTPAfter(context.Background())
	s.Runner = r
	if res, err := s.Web().Do(context.Background(), sys.HTTPRequest{URL: "http://127.0.0.1/x"}); err != nil || res.Code != 204 {
		t.Fatalf("%+v %v", res, err)
	}
}

// A transient answer's Retry-After (s, at most a minute) is the wait; without one the waits double from a second.
func TestRetryAfterIsTheWait(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch n.Add(1) {
		case 1:
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(503)
		case 2:
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(429)
		case 3:
			w.WriteHeader(503)
		default:
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer srv.Close()
	var waits []time.Duration
	h := sys.NetHTTP{Sleep: func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }}
	if res, err := h.Do(context.Background(), sys.HTTPRequest{URL: srv.URL, Retries: 3}); err != nil || res.Code != 200 {
		t.Fatalf("%+v %v", res, err)
	}
	if want := []time.Duration{3 * time.Second, time.Minute, 4 * time.Second}; fmt.Sprint(waits) != fmt.Sprint(want) {
		t.Errorf("waits %v, want %v", waits, want)
	}
}
