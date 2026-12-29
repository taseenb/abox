package proxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/testkey"
)

// Dummy values: none is a real key.
const (
	twilioValue = "twilio_realToken42"
	filesValue  = "files_realValue77"
	agentUID    = 1002
	personUID   = 1003
)

var (
	stripeValue = testkey.Of("stripe", "realValue0123456789")
	stripePH    = testkey.Of("placeholder", strings.Repeat("a", 32))
	twilioPH    = "ABOXPH" + strings.Repeat("t", 32)
	filesPH     = "ABOXPH" + strings.Repeat("f", 32)
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

type rig struct {
	t        *testing.T
	proxyURL *url.URL
	boxCA    *x509.CertPool
	realCA   *x509.CertPool
	log      *syncBuffer
	uid      uint32
	mu       sync.Mutex
	names    map[string][]netip.Addr
	dials    []string
	srv      *Server
}

var (
	publicAddr = netip.MustParseAddr("203.0.113.10")
	boxAddr    = netip.MustParseAddr("192.0.2.5")
	boxAddr6   = netip.MustParseAddr("2001:db8::5")
)

func (r *rig) resolve(_ context.Context, host string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if addrs, ok := r.names[strings.ToLower(host)]; ok {
		return addrs, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func (r *rig) setName(host string, addrs ...netip.Addr) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.names[host] = addrs
}

func (r *rig) dialled() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.dials...)
}

func echo(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/ws" {
		hj, _ := w.(http.Hijacker)
		conn, brw, err := hj.Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		fmt.Fprintf(brw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nX-Saw-Auth: %s\r\nX-Saw-Value: %t\r\n\r\n",
			r.Header.Get("Authorization"), r.Header.Get("Authorization") == "Bearer "+stripeValue)
		_ = brw.Flush()
		line, _ := brw.ReadString('\n')
		fmt.Fprintf(brw, "echo %s", line)
		_ = brw.Flush()
		return
	}
	if r.URL.Path == "/reflect" {
		// a host that echoes request headers into its response headers (CORS, an idempotency key)
		w.Header().Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
		w.Header().Set("Idempotency-Key", r.Header.Get("Idempotency-Key"))
		w.Header().Set("X-Echo-Auth", r.Header.Get("Authorization"))
	}
	if r.URL.Path == "/stream" {
		fmt.Fprint(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"method": r.Method, "path": r.URL.Path, "query": r.URL.RawQuery, "headers": r.Header, "host": r.Host})
}

func realCert(t *testing.T, root *x509.Certificate, rootKey *ecdsa.PrivateKey, names ...string) tls.Certificate {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, root, &k.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}
}

func newRig(t *testing.T, opts ...func(*Config)) *rig {
	t.Helper()
	// the "internet": one TLS echo server signed by a non-box-CA root, and a plain one
	rootKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	rootTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test root"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	rootDER, _ := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	root, _ := x509.ParseCertificate(rootDER)
	tlsUp := httptest.NewUnstartedServer(http.HandlerFunc(echo))
	tlsUp.TLS = &tls.Config{Certificates: []tls.Certificate{realCert(t, root, rootKey, "api.stripe.com", "files.stripe.com", "api.twilio.com", "unbound.example.org")}}
	tlsUp.StartTLS()
	t.Cleanup(tlsUp.Close)
	plainUp := httptest.NewServer(http.HandlerFunc(echo))
	t.Cleanup(plainUp.Close)
	r := &rig{t: t, log: &syncBuffer{}, uid: agentUID, realCA: x509.NewCertPool(), boxCA: x509.NewCertPool(), names: map[string][]netip.Addr{}}
	for _, name := range []string{"api.stripe.com", "files.stripe.com", "api.twilio.com", "unbound.example.org", "plain.example.org"} {
		r.names[name] = []netip.Addr{publicAddr}
	}
	r.realCA.AddCert(root)
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		r.mu.Lock()
		r.dials = append(r.dials, addr)
		r.mu.Unlock()
		_, port, _ := net.SplitHostPort(addr)
		target := tlsUp.Listener.Addr().String()
		if port == "80" {
			target = plainUp.Listener.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, network, target)
	}

	recs := []box.RepoSecret{
		{Repo: "acme/web", Name: "STRIPE_SECRET_KEY", Class: box.ClassSecret, Credential: box.RepoSecretCredential("acme/web", "STRIPE_SECRET_KEY"), Placeholder: stripePH, Hosts: []string{"api.stripe.com"}},
		{Repo: "acme/web", Name: "TWILIO_AUTH_TOKEN", Class: box.ClassSecret, Credential: box.RepoSecretCredential("acme/web", "TWILIO_AUTH_TOKEN"), Placeholder: twilioPH, Hosts: []string{"*.twilio.com"}},
		{Repo: "acme/api", Name: "FILES_KEY", Class: box.ClassSecret, Credential: box.RepoSecretCredential("acme/api", "FILES_KEY"), Placeholder: filesPH, Hosts: []string{"files.stripe.com"}},
	}
	certPEM, keyPEM, err := box.NewProxyCA(box.BoundHosts(recs), time.Now(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := box.ParseProxyCA(certPEM)
	key, err := secret.ParseECKey(keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	r.boxCA.AddCert(ca)
	cfg := Config{
		Bindings: box.BindingsOf(recs),
		Values: map[string]secret.Secret{
			recs[0].Credential: secret.FromString(stripeValue), recs[1].Credential: secret.FromString(twilioValue), recs[2].Credential: secret.FromString(filesValue),
		},
		CACert: ca, CAKey: key, UIDs: []uint32{agentUID, personUID}, Log: r.log, Dial: dial, Resolve: r.resolve,
		OwnAddrs: func() ([]netip.Addr, error) { return []netip.Addr{boxAddr, boxAddr6}, nil },
		Owner: func(client, server netip.AddrPort) (uint32, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			if !client.Addr().IsLoopback() || server.Port() == 0 {
				return 0, fmt.Errorf("odd addresses %s %s", client, server)
			}
			return r.uid, nil
		},
		Upstream: &http.Transport{DialContext: dial, TLSClientConfig: &tls.Config{RootCAs: r.realCA}, ForceAttemptHTTP2: true},
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.srv = s
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = ln.Close() })
	r.proxyURL, _ = url.Parse("http://" + ln.Addr().String())
	return r
}

func (r *rig) client(roots *x509.CertPool) *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(r.proxyURL), TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: true}}
}

type echoed struct {
	Method, Path, Query, Host string
	Headers                   http.Header
}

func (r *rig) call(c *http.Client, method, target string, h http.Header) (echoed, int) {
	r.t.Helper()
	req, _ := http.NewRequest(method, target, nil)
	for k, v := range h {
		req.Header[k] = v
	}
	resp, err := c.Do(req)
	if err != nil {
		r.t.Fatalf("%s %s: %v", method, target, err)
	}
	defer resp.Body.Close()
	var e echoed
	data, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(data, &e)
	return e, resp.StatusCode
}

func TestABoundHostGetsTheValueAndTheLogSaysWhichNeverWhat(t *testing.T) {
	var counted []string
	r := newRig(t, func(c *Config) { c.Requests = func(secret, host string) { counted = append(counted, secret+" "+host) } })
	c := r.client(r.boxCA) // only the box CA: the answer proves the proxy terminated TLS
	got, code := r.call(c, "POST", "https://api.stripe.com/v1/charges?amount=100&key="+stripePH, http.Header{
		"Authorization": {"Bearer " + stripePH}, "X-Other-Host": {filesPH}, "X-Twilio": {twilioPH}})
	if code != 200 || got.Headers.Get("Authorization") != "Bearer "+stripeValue {
		t.Fatalf("%d %+v", code, got)
	}
	if got.Headers.Get("X-Other-Host") != filesPH || got.Headers.Get("X-Twilio") != twilioPH || !strings.Contains(got.Query, "key="+stripePH) {
		t.Errorf("%+v", got)
	}
	if got.Host != "api.stripe.com" {
		t.Errorf("host %q", got.Host)
	}
	got, _ = r.call(c, "GET", "https://api.twilio.com/2010-04-01/Accounts", http.Header{
		"Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte("AC_dummy:"+twilioPH))}})
	if want := "Basic " + base64.StdEncoding.EncodeToString([]byte("AC_dummy:"+twilioValue)); got.Headers.Get("Authorization") != want {
		t.Errorf("basic: %q", got.Headers.Get("Authorization"))
	}
	// a wildcard's request is counted under it: the name that an agent chose reaches no page
	if want := []string{"STRIPE_SECRET_KEY api.stripe.com", "TWILIO_AUTH_TOKEN *.twilio.com"}; !slices.Equal(counted, want) {
		t.Errorf("counted %q, want %q", counted, want)
	}
	log := r.log.String()
	for _, want := range []string{"put acme/web STRIPE_SECRET_KEY into api.stripe.com POST /v1/charges\n", "put acme/web TWILIO_AUTH_TOKEN into api.twilio.com GET /2010-04-01/Accounts\n"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log has no %q:\n%s", want, log)
		}
	}
	for _, never := range []string{stripeValue, twilioValue, filesValue, "amount=", "?", stripePH} {
		if strings.Contains(log, never) {
			t.Errorf("the log holds %q:\n%s", never, log)
		}
	}
}

func TestAnUnboundHostIsABlindTunnel(t *testing.T) {
	r := newRig(t)
	// the client trusts the real roots only: the tunnel must not be intercepted
	got, code := r.call(r.client(r.realCA), "GET", "https://unbound.example.org/x", http.Header{"Authorization": {"Bearer " + stripePH}})
	if code != 200 || got.Headers.Get("Authorization") != "Bearer "+stripePH {
		t.Fatalf("%d %+v", code, got)
	}
	if _, err := r.client(r.boxCA).Get("https://unbound.example.org/x"); err == nil {
		t.Error("the box CA was accepted for an unbound host")
	}
	if strings.Contains(r.log.String(), "put ") {
		t.Errorf("injected into a tunnel: %s", r.log.String())
	}
}

func TestPlainHTTPIsNeverInjected(t *testing.T) {
	r := newRig(t)
	got, code := r.call(r.client(r.boxCA), "GET", "http://api.stripe.com/v1/charges", http.Header{"Authorization": {"Bearer " + stripePH}})
	if code != 200 || got.Headers.Get("Authorization") != "Bearer "+stripePH {
		t.Fatalf("%d %+v", code, got)
	}
}

func TestThePersonsAccountMayUseIt(t *testing.T) {
	r := newRig(t)
	r.mu.Lock()
	r.uid = personUID
	r.mu.Unlock()
	got, code := r.call(r.client(r.boxCA), "GET", "https://api.stripe.com/v1/charges", http.Header{"Authorization": {"Bearer " + stripePH}})
	if code != 200 || strings.Contains(got.Headers.Get("Authorization"), stripePH) {
		t.Fatalf("%d %+v", code, got)
	}
}

func TestNoOtherAccountMayUseIt(t *testing.T) {
	r := newRig(t)
	r.mu.Lock()
	r.uid = 999
	r.mu.Unlock()
	if _, err := r.client(r.boxCA).Get("https://api.stripe.com/v1/charges"); err == nil {
		t.Fatal("a CONNECT from another account went through")
	}
	resp, err := r.client(nil).Get("http://plain.example.org/")
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("plain: %v %v", err, resp)
	}
	resp.Body.Close()
	if !strings.Contains(r.log.String(), "refused uid 999: only the agents' account and the person's may use the secrets proxy") {
		t.Errorf("%s", r.log.String())
	}
}

// A TLS name other than the CONNECT's host gets no certificate: the binding is the CONNECT's.
func TestTheTLSNameMustBeTheConnectsHost(t *testing.T) {
	r := newRig(t)
	conn := r.connect("api.stripe.com:443")
	tc := tls.Client(conn, &tls.Config{ServerName: "files.stripe.com", RootCAs: r.boxCA})
	if err := tc.Handshake(); err == nil {
		t.Error("a handshake for another name inside the CONNECT")
	}
	_ = tc.Close()
}

func (r *rig) connect(target string) net.Conn {
	r.t.Helper()
	conn, err := net.Dial("tcp", r.proxyURL.Host)
	if err != nil {
		r.t.Fatal(err)
	}
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != 200 {
		r.t.Fatalf("CONNECT: %v %v", err, resp)
	}
	return conn
}

func TestStreamsAndUpgradesPassThrough(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.stripe.com/stream", nil)
	resp, err := r.client(r.boxCA).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != "data: one\n" {
		t.Errorf("%q %v", line, err)
	}
	cancel()
	resp.Body.Close()

	conn := r.connect("api.stripe.com:443")
	tc := tls.Client(conn, &tls.Config{ServerName: "api.stripe.com", RootCAs: r.boxCA, NextProtos: []string{"http/1.1"}})
	defer tc.Close()
	fmt.Fprintf(tc, "GET /ws HTTP/1.1\r\nHost: api.stripe.com\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nAuthorization: Bearer %s\r\n\r\n", stripePH)
	br := bufio.NewReader(tc)
	up, err := http.ReadResponse(br, nil)
	if err != nil || up.StatusCode != 101 || up.Header.Get("X-Saw-Value") != "true" || up.Header.Get("X-Saw-Auth") != "Bearer "+stripePH {
		t.Fatalf("%v %+v", err, up)
	}
	fmt.Fprint(tc, "ping\n")
	if got, _ := br.ReadString('\n'); got != "echo ping\n" {
		t.Errorf("%q", got)
	}
}

// A placeholder goes into credential headers only; a response header that repeats the value shows the placeholder.
func TestOnlyCredentialHeadersGetTheValueAndResponsesNeverCarryIt(t *testing.T) {
	r := newRig(t)
	c := r.client(r.boxCA)
	req, err := http.NewRequest("GET", "https://api.stripe.com/reflect", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+stripePH)
	req.Header.Set("Origin", stripePH)
	req.Header.Set("Idempotency-Key", stripePH)
	req.Header.Set("User-Agent", "agent "+stripePH)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var e echoed
	data, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(data, &e)
	if e.Headers.Get("Authorization") != "Bearer "+stripeValue {
		t.Fatalf("the credential header did not get the value: %+v", e)
	}
	for _, h := range []string{"Origin", "Idempotency-Key", "User-Agent"} {
		if strings.Contains(e.Headers.Get(h), stripeValue) || !strings.Contains(e.Headers.Get(h), stripePH) {
			t.Errorf("%s got the value: %q", h, e.Headers.Get(h))
		}
	}
	for name, values := range resp.Header {
		for _, v := range values {
			if strings.Contains(v, stripeValue) {
				t.Errorf("the response header %s carries the value", name)
			}
		}
	}
	if resp.Header.Get("X-Echo-Auth") != "Bearer "+stripePH {
		t.Errorf("the echoed credential: %q", resp.Header.Get("X-Echo-Auth"))
	}
}
