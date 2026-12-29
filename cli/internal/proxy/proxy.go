// Package proxy is the secrets proxy: an HTTP proxy on the box's loopback that only the agents' account and the person's may use. A
// CONNECT to a host no secret is bound to is a blind tunnel; to a bound host it is terminated with a box CA
// certificate, and each request goes on over TLS with every placeholder bound to that host replaced by its value in the
// headers. Plain HTTP is forwarded, never injected. The log never holds a value or a query string.
package proxy

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

type Config struct {
	Bindings box.ProxyBindings
	Values   map[string]secret.Secret
	CACert   *x509.Certificate
	CAKey    secret.ECKey
	// UIDs: the accounts it serves
	UIDs  []uint32
	Owner func(client, server netip.AddrPort) (uint32, error)
	// Upstream sends requests on; nil: system roots, no proxy, dialling each request's checked addresses
	Upstream http.RoundTripper
	Dial     func(ctx context.Context, network, addr string) (net.Conn, error)
	Resolve  func(ctx context.Context, host string) ([]netip.Addr, error)
	OwnAddrs func() ([]netip.Addr, error)
	Log      io.Writer
	Now      func() time.Time
	// Requests counts what each secret was put into; nil: nobody does
	Requests func(secret, host string)
}

const leafLife = 24 * time.Hour

type Server struct {
	cfg        Config
	upstream   http.RoundTripper
	leafKey    *ecdsa.PrivateKey
	mu         sync.Mutex
	leaves     map[string]*tls.Certificate
	logMu      sync.Mutex
	ownMu      sync.Mutex
	own        map[netip.Addr]bool
	ownAt      time.Time
	ownFailing bool
}

func New(cfg Config) (*Server, error) {
	if cfg.CACert == nil || cfg.CAKey.IsEmpty() || cfg.Owner == nil {
		return nil, errors.New("the proxy needs the CA's certificate and key and a way to tell its callers")
	}
	if cfg.Log == nil {
		cfg.Log = io.Discard
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Dial == nil {
		cfg.Dial = (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext
	}
	if cfg.Resolve == nil {
		cfg.Resolve = lookupNetIP
	}
	if cfg.Requests == nil {
		cfg.Requests = func(string, string) {}
	}
	if cfg.OwnAddrs == nil {
		cfg.OwnAddrs = procOwnAddrs
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, upstream: cfg.Upstream, leafKey: key, leaves: map[string]*tls.Certificate{}}
	if s.upstream == nil {
		s.upstream = &http.Transport{
			Proxy:               nil,
			DialContext:         s.dialUpstream,
			ForceAttemptHTTP2:   true,
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout: 15 * time.Second,
			IdleConnTimeout:     90 * time.Second,
			MaxIdleConns:        64,
		}
	}
	s.ownAddrs()
	return s, nil
}

func (s *Server) Serve(ln net.Listener) error {
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 30 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	return srv.Serve(ln)
}

func (s *Server) logf(format string, args ...any) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	fmt.Fprintf(s.cfg.Log, "%s %s\n", s.cfg.Now().UTC().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if uid, err := s.caller(r); err != nil || !slices.Contains(s.cfg.UIDs, uid) {
		who := "an unknown caller"
		if err == nil {
			who = fmt.Sprintf("uid %d", uid)
		}
		s.logf("refused %s: only the agents' account and the person's may use the secrets proxy", who)
		http.Error(w, "abox secrets proxy: only the agents' account and the person's may use it", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodConnect {
		host, port, err := net.SplitHostPort(r.Host)
		if err != nil || host == "" || port == "" {
			http.Error(w, "abox secrets proxy: CONNECT needs host:port", http.StatusBadRequest)
			return
		}
		d, ok := s.destination(w, r, host, port)
		if !ok {
			return
		}
		if binds := s.cfg.Bindings.For(host); len(binds) > 0 {
			s.intercept(w, d, binds)
			return
		}
		s.tunnel(w, r, d)
		return
	}
	s.forwardPlain(w, r)
}

func (s *Server) caller(r *http.Request) (uint32, error) {
	client, server, err := sys.RequestPeers(r)
	if err != nil {
		return 0, err
	}
	return s.cfg.Owner(client, server)
}

func (s *Server) tunnel(w http.ResponseWriter, r *http.Request, d dest) {
	up, err := s.dialChecked(r.Context(), d)
	if err != nil {
		http.Error(w, "abox secrets proxy: could not reach "+r.Host, http.StatusBadGateway)
		return
	}
	conn, brw, err := hijack(w)
	if err != nil {
		_ = up.Close()
		return
	}
	go func() {
		_, _ = io.Copy(up, brw.Reader)
		if c, ok := up.(interface{ CloseWrite() error }); ok {
			_ = c.CloseWrite()
		}
	}()
	_, _ = io.Copy(conn, up)
	_ = up.Close()
	_ = conn.Close()
}

func hijack(w http.ResponseWriter) (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("no hijacker")
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		return nil, nil, err
	}
	if _, err := conn.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n")); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return conn, brw, nil
}

func (s *Server) intercept(w http.ResponseWriter, d dest, binds []box.ProxyBinding) {
	host, port := d.host, d.port
	conn, brw, err := hijack(w)
	if err != nil {
		return
	}
	tconn := tls.Server(&bufferedConn{Conn: conn, r: brw.Reader}, &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"http/1.1"},
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if hello.ServerName != "" && !strings.EqualFold(strings.TrimSuffix(hello.ServerName, "."), host) {
				s.logf("refused a TLS name %q inside a CONNECT to %s", hello.ServerName, host)
				return nil, errors.New("the TLS name is not the CONNECT's host")
			}
			return s.leaf(host)
		},
	})
	var inj []sys.Injection
	var names, secrets, bound []string
	for _, b := range binds {
		if v, ok := s.cfg.Values[b.Credential]; ok {
			inj = append(inj, sys.Injection{Placeholder: b.Placeholder, Value: v})
			names = append(names, b.Repo+" "+b.Name)
			secrets = append(secrets, b.Name)
			// as the binding has it: the name under a wildcard is the caller's
			bound = append(bound, b.Hosts[slices.IndexFunc(b.Hosts, func(h string) bool { return box.HostMatches(h, host) })])
		}
	}
	target := net.JoinHostPort(strings.ToLower(host), port)
	hostHeader := strings.ToLower(host)
	if port != "443" {
		hostHeader = target
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = "https", target, hostHeader
			for _, i := range sys.InjectHeaders(pr.Out.Header, inj) {
				s.cfg.Requests(secrets[i], bound[i])
				s.logf("put %s into %s %s %s", names[i], host, pr.In.Method, pathOf(pr.In.URL))
			}
		},
		// a response never carries a value back: an echoed credential shows its placeholder
		ModifyResponse: func(resp *http.Response) error {
			sys.ScrubHeaders(resp.Header, inj)
			return nil
		},
		Transport:     s.upstream,
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err
			}
			if refused := (*refusedError)(nil); errors.As(err, &refused) {
				s.refuse(w, r.Method, target, refused)
				return
			}
			s.logf("could not reach %s for %s %s: %v", host, r.Method, pathOf(r.URL), err)
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	srv := &http.Server{Handler: rp, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 5 * time.Minute, ErrorLog: log.New(io.Discard, "", 0),
		BaseContext: func(net.Listener) context.Context { return withDest(context.Background(), d) }}
	_ = srv.Serve(newOneConn(tconn))
}

func (s *Server) forwardPlain(w http.ResponseWriter, r *http.Request) {
	if r.URL.Scheme != "http" || r.URL.Hostname() == "" {
		http.Error(w, "abox secrets proxy: send an absolute http:// URL, or CONNECT for https", http.StatusBadRequest)
		return
	}
	port := r.URL.Port()
	if port == "" {
		port = "80"
	}
	d, ok := s.destination(w, r, r.URL.Hostname(), port)
	if !ok {
		return
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = "http", pr.In.URL.Host, pr.In.Host
		},
		Transport:     s.upstream,
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if refused := (*refusedError)(nil); errors.As(err, &refused) {
				s.refuse(w, r.Method, net.JoinHostPort(d.host, d.port), refused)
				return
			}
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	rp.ServeHTTP(w, r.WithContext(withDest(r.Context(), d)))
}

func pathOf(u *url.URL) string {
	if u == nil || u.Path == "" {
		return "/"
	}
	return u.EscapedPath()
}

func (s *Server) leaf(host string) (*tls.Certificate, error) {
	host = strings.ToLower(host)
	now := s.cfg.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.leaves[host]; ok && c.Leaf != nil && c.Leaf.NotAfter.After(now.Add(time.Hour)) {
		return c, nil
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	notAfter := now.Add(leafLife)
	if s.cfg.CACert.NotAfter.Before(notAfter) {
		notAfter = s.cfg.CACert.NotAfter
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, s.cfg.CACert, &s.leafKey.PublicKey, s.cfg.CAKey)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	c := &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: s.leafKey, Leaf: leaf}
	s.leaves[host] = c
	return c, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

type oneConn struct {
	conn net.Conn
	once sync.Once
	done chan struct{}
	took bool
	mu   sync.Mutex
}

func newOneConn(c net.Conn) *oneConn {
	o := &oneConn{done: make(chan struct{})}
	o.conn = &closeNotify{Conn: c, o: o}
	return o
}

func (o *oneConn) Accept() (net.Conn, error) {
	o.mu.Lock()
	took := o.took
	o.took = true
	o.mu.Unlock()
	if !took {
		return o.conn, nil
	}
	<-o.done
	return nil, net.ErrClosed
}

func (o *oneConn) Close() error   { o.once.Do(func() { close(o.done) }); return nil }
func (o *oneConn) Addr() net.Addr { return o.conn.LocalAddr() }

type closeNotify struct {
	net.Conn
	o *oneConn
}

func (c *closeNotify) Close() error {
	err := c.Conn.Close()
	_ = c.o.Close()
	return err
}
