package proxy

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

func (r *rig) connectStatus(target string) int {
	r.t.Helper()
	conn, err := net.Dial("tcp", r.proxyURL.Host)
	if err != nil {
		r.t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		r.t.Fatalf("CONNECT %s: %v", target, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (r *rig) plainStatus(target string) int {
	r.t.Helper()
	resp, err := r.client(nil).Get("http://" + target + "/")
	if err != nil {
		r.t.Fatalf("GET http://%s/: %v", target, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// The box itself and its local network (link-local, the cloud's metadata service, included) get a 403 before any dial,
// by the address that a name resolves to.
func TestTheBoxAndItsLocalNetworkAreRefusedBeforeAnyDial(t *testing.T) {
	r := newRig(t)
	r.setName("localhost", netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1"))
	r.setName("metadata.example.org", netip.MustParseAddr("169.254.169.254"))
	r.setName("box.example.org", boxAddr6)
	r.setName("nas.example.org", publicAddr, netip.MustParseAddr("192.168.1.20"))
	r.setName("loopy.example.org", publicAddr, netip.MustParseAddr("127.0.0.1"))
	r.setName("mapped.example.org", netip.AddrFrom16(boxAddr.As16()))
	targets := []string{
		"127.0.0.1:22", "127.1.2.3:4096", "[::1]:4096", "localhost:4096", "LOCALHOST:4096",
		"169.254.169.254:80", "[fe80::1]:443", "metadata.example.org:80",
		"192.0.2.5:8080", "[2001:db8::5]:443", "box.example.org:443",
		"0.0.0.0:80", "0.1.2.3:80", "[::]:80", "[::ffff:127.0.0.1]:443", "[::ffff:169.254.169.254]:80",
		"[::ffff:192.0.2.5]:8080", "[::ffff:0.1.2.3]:80", "mapped.example.org:443",
		"loopy.example.org:443",
		"192.168.1.20:443", "10.0.0.5:443", "172.16.0.9:443", "100.64.0.9:443", "[fd00::9]:443", "[::ffff:10.0.0.5]:443", "nas.example.org:443",
	}
	for _, target := range targets {
		if code := r.connectStatus(target); code != http.StatusForbidden {
			t.Errorf("CONNECT %s: %d", target, code)
		}
		if code := r.plainStatus(target); code != http.StatusForbidden {
			t.Errorf("GET http://%s/: %d", target, code)
		}
	}
	if d := r.dialled(); len(d) != 0 {
		t.Errorf("dialled %v", d)
	}
	log := r.log.String()
	for _, want := range []string{
		"refused CONNECT 127.0.0.1:22: 127.0.0.1 is on this box or its local network\n",
		"refused GET 169.254.169.254:80: 169.254.169.254 is on this box or its local network\n",
		"refused CONNECT loopy.example.org:443: loopy.example.org (127.0.0.1) is on this box or its local network\n",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the log has no %q:\n%s", want, log)
		}
	}
}

// a name that points at the box gets no TLS and no secret
func TestABoundHostOnTheBoxIsRefused(t *testing.T) {
	r := newRig(t)
	r.setName("api.stripe.com", netip.MustParseAddr("127.0.0.1"))
	if code := r.connectStatus("api.stripe.com:443"); code != http.StatusForbidden {
		t.Fatalf("CONNECT: %d", code)
	}
	if log := r.log.String(); strings.Contains(log, "put ") || len(r.dialled()) != 0 {
		t.Errorf("went on: %v\n%s", r.dialled(), log)
	}
}

func TestAnUnknownNameIsABadGateway(t *testing.T) {
	r := newRig(t)
	if code := r.connectStatus("nowhere.example.org:443"); code != http.StatusBadGateway {
		t.Errorf("CONNECT: %d", code)
	}
	if code := r.plainStatus("nowhere.example.org"); code != http.StatusBadGateway {
		t.Errorf("plain: %d", code)
	}
	if d := r.dialled(); len(d) != 0 {
		t.Errorf("dialled %v", d)
	}
}

func TestAPublicHostIsDialledAtItsCheckedAddress(t *testing.T) {
	r := newRig(t)
	got, code := r.call(r.client(r.realCA), "GET", "https://unbound.example.org/x", nil)
	if code != 200 || got.Path != "/x" {
		t.Fatalf("%d %+v", code, got)
	}
	if d := r.dialled(); len(d) != 1 || d[0] != "203.0.113.10:443" {
		t.Errorf("dialled %v", d)
	}
}

type rebinding struct {
	mu    sync.Mutex
	calls int
}

func (b *rebinding) resolve(_ context.Context, host string) ([]netip.Addr, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	if b.calls == 1 {
		return []netip.Addr{publicAddr}, nil
	}
	return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
}

func TestTheDefaultUpstreamDialsTheCheckedAddressOnly(t *testing.T) {
	b := &rebinding{}
	r := newRig(t, func(c *Config) { c.Upstream, c.Resolve = nil, b.resolve })
	got, code := r.call(r.client(nil), "GET", "http://plain.example.org/v1/x", nil)
	if code != 200 || got.Path != "/v1/x" || got.Host != "plain.example.org" {
		t.Fatalf("%d %+v", code, got)
	}
	if d := r.dialled(); len(d) != 1 || d[0] != "203.0.113.10:80" {
		t.Errorf("dialled %v", d)
	}
	b.mu.Lock()
	calls := b.calls
	b.mu.Unlock()
	if calls != 1 {
		t.Errorf("resolved %d times", calls)
	}
}

// A dial the request's check did not cover is checked first.
func TestTheDefaultUpstreamChecksAnyOtherDestination(t *testing.T) {
	var dials []string
	s := newRig(t, func(c *Config) {
		c.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			dials = append(dials, addr)
			return nil, errors.New("no network in this test")
		}
		c.Resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
		}
	}).srv
	ctx := withDest(context.Background(), dest{host: "public.example.org", port: "443", addrs: []netip.Addr{publicAddr}})
	_, err := s.dialUpstream(ctx, "tcp", "metadata.example.org:80")
	var refused *refusedError
	if !errors.As(err, &refused) || len(dials) != 0 {
		t.Fatalf("%v %v", err, dials)
	}
	if _, err := s.dialUpstream(ctx, "tcp", "PUBLIC.example.org:443"); err == nil || len(dials) != 1 || dials[0] != "203.0.113.10:443" {
		t.Errorf("%v %v", err, dials)
	}
}

type pipeDial struct {
	mu     sync.Mutex
	dials  []string
	fail   map[string]bool
	hang   map[string]bool
	closed []string
}

type trackedConn struct {
	net.Conn
	d    *pipeDial
	addr string
}

func (c *trackedConn) Close() error {
	c.d.mu.Lock()
	c.d.closed = append(c.d.closed, c.addr)
	c.d.mu.Unlock()
	return c.Conn.Close()
}

func (p *pipeDial) dial(ctx context.Context, _, addr string) (net.Conn, error) {
	p.mu.Lock()
	p.dials = append(p.dials, addr)
	fail, hang := p.fail[addr], p.hang[addr]
	p.mu.Unlock()
	switch {
	case fail:
		return nil, fmt.Errorf("connect %s: refused", addr)
	case hang:
		<-ctx.Done()
		return nil, ctx.Err()
	}
	a, b := net.Pipe()
	go func() { _ = b.Close() }()
	return &trackedConn{Conn: a, d: p, addr: addr}, nil
}

func TestDialCheckedFallsBackToTheNextAddress(t *testing.T) {
	six := netip.MustParseAddr("2001:db8::1")
	d := dest{host: "two.example.org", port: "443", addrs: []netip.Addr{six, publicAddr}}
	for name, p := range map[string]*pipeDial{
		"fails": {fail: map[string]bool{"[2001:db8::1]:443": true}},
		"hangs": {hang: map[string]bool{"[2001:db8::1]:443": true}},
	} {
		s := &Server{cfg: Config{Dial: p.dial}}
		start := time.Now()
		conn, err := s.dialChecked(context.Background(), d)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = conn.Close()
		if c, ok := conn.(*trackedConn); !ok || c.addr != "203.0.113.10:443" {
			t.Errorf("%s: connected to %v", name, conn)
		}
		if el := time.Since(start); el > 5*time.Second {
			t.Errorf("%s: took %v", name, el)
		}
		p.mu.Lock()
		if len(p.dials) != 2 || p.dials[0] != "[2001:db8::1]:443" {
			t.Errorf("%s: dialled %v", name, p.dials)
		}
		p.mu.Unlock()
	}
	p := &pipeDial{fail: map[string]bool{"[2001:db8::1]:443": true, "203.0.113.10:443": true}}
	s := &Server{cfg: Config{Dial: p.dial}}
	if _, err := s.dialChecked(context.Background(), d); err == nil || !strings.Contains(err.Error(), "2001:db8::1") {
		t.Errorf("%v", err)
	}
}

func TestTheBoxsOwnAddressesComeFromProc(t *testing.T) {
	fibTrie := `Main:
  +-- 0.0.0.0/0 3 0 5
     |-- 0.0.0.0
        /0 universe UNICAST
     +-- 127.0.0.0/8 2 0 2
        +-- 127.0.0.0/31 1 0 0
           |-- 127.0.0.0
              /8 host LOCAL
           |-- 127.0.0.1
              /32 host LOCAL
        |-- 127.255.255.255
           /32 link BROADCAST
     +-- 192.168.1.0/24 2 0 2
        |-- 192.168.1.0
           /24 link UNICAST
        |-- 192.168.1.42
           /32 host LOCAL
        |-- 192.168.1.255
           /32 link BROADCAST
Local:
  +-- 192.168.1.0/24 2 0 2
     |-- 192.168.1.42
        /32 host LOCAL
`
	ifInet6 := `00000000000000000000000000000001 01 80 10 80       lo
fe800000000000000a0027fffe8d1c2e 02 40 20 80     eth0
20010db8000000000000000000000005 02 40 00 00     eth0
`
	files := map[string]string{"/proc/self/net/fib_trie": fibTrie, "/proc/self/net/if_inet6": ifInet6}
	read := func(p string) ([]byte, error) {
		if v, ok := files[p]; ok {
			return []byte(v), nil
		}
		return nil, fs.ErrNotExist
	}
	got, err := readOwnAddrs(read)
	if err != nil {
		t.Fatal(err)
	}
	want := "127.0.0.1 192.168.1.42 192.168.1.42 ::1 fe80::a00:27ff:fe8d:1c2e 2001:db8::5"
	if s := fmt.Sprint(got); s != "["+want+"]" {
		t.Errorf("got %s\nwant [%s]", s, want)
	}
	delete(files, "/proc/self/net/if_inet6")
	if got, err := readOwnAddrs(read); err != nil || len(got) != 3 {
		t.Errorf("%v %v", got, err)
	}
	delete(files, "/proc/self/net/fib_trie")
	if _, err := readOwnAddrs(read); err == nil {
		t.Error("no fib_trie read as no addresses")
	}
}

// Unreadable own addresses are logged once; loopback and link-local are still refused.
func TestUnreadableOwnAddressesStillRefuseLoopback(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var mu sync.Mutex
	reads, fail := 0, true
	r := newRig(t, func(c *Config) {
		c.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
		c.OwnAddrs = func() ([]netip.Addr, error) {
			mu.Lock()
			defer mu.Unlock()
			reads++
			if fail {
				return nil, errors.New("permission denied")
			}
			return []netip.Addr{boxAddr}, nil
		}
	})
	s, log := r.srv, r.log
	advance := func() { mu.Lock(); now = now.Add(ownLife); mu.Unlock() }
	for _, host := range []string{"127.0.0.1", "169.254.169.254", "::1"} {
		if _, err := s.check(context.Background(), host, "80"); err == nil {
			t.Errorf("%s accepted", host)
		}
	}
	advance()
	if _, err := s.check(context.Background(), boxAddr.String(), "80"); err != nil {
		t.Errorf("unread own address refused: %v", err)
	}
	if n := strings.Count(log.String(), "could not read the box's own addresses: permission denied"); n != 1 {
		t.Errorf("said %d times:\n%s", n, log.String())
	}
	mu.Lock()
	fail = false
	mu.Unlock()
	if _, err := s.check(context.Background(), boxAddr.String(), "80"); err != nil {
		t.Errorf("read again before ownLife: %v", err)
	}
	advance()
	if _, err := s.check(context.Background(), boxAddr.String(), "80"); err == nil {
		t.Error("the box's own address accepted once read")
	}
	mu.Lock()
	defer mu.Unlock()
	if reads != 3 {
		t.Errorf("read %d times", reads)
	}
}
