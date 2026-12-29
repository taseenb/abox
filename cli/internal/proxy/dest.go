package proxy

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Where a request may go: never to the box itself nor to its local network (the cloud's metadata service included). A name is
// resolved once and the checked addresses are the ones dialled, so DNS rebinding changes nothing.

const dialTimeout = 15 * time.Second

const fallbackDelay = 300 * time.Millisecond

const ownLife = 10 * time.Second

type dest struct {
	host, port string
	addrs      []netip.Addr
}

type destKey struct{}

func withDest(ctx context.Context, d dest) context.Context {
	return context.WithValue(ctx, destKey{}, d)
}

type refusedError struct {
	host string
	addr netip.Addr
}

func (e *refusedError) Error() string {
	if _, err := netip.ParseAddr(e.host); err == nil {
		return e.host + " is on this box or its local network"
	}
	return fmt.Sprintf("%s (%s) is on this box or its local network", e.host, e.addr)
}

// closed: the box's own address (a public one too) or its local network's; an IPv4-mapped address counts as its IPv4.
func closed(a netip.Addr, own map[netip.Addr]bool) bool {
	a = a.WithZone("").Unmap()
	return box.ClosedAddress(a) || (a.Is4() && a.As4()[0] == 0) || own[a]
}

func (s *Server) check(ctx context.Context, host, port string) (dest, error) {
	d := dest{host: host, port: port}
	if a, err := netip.ParseAddr(host); err == nil {
		d.addrs = []netip.Addr{a}
	} else {
		ctx, cancel := context.WithTimeout(ctx, dialTimeout)
		defer cancel()
		addrs, err := s.cfg.Resolve(ctx, host)
		if err != nil {
			return dest{}, err
		}
		if len(addrs) == 0 {
			return dest{}, fmt.Errorf("%s has no address", host)
		}
		d.addrs = append([]netip.Addr(nil), addrs...)
	}
	own := s.ownAddrs()
	for i, a := range d.addrs {
		if closed(a, own) {
			return dest{}, &refusedError{host: host, addr: a.Unmap()}
		}
		d.addrs[i] = a.Unmap()
	}
	return d, nil
}

func (s *Server) destination(w http.ResponseWriter, r *http.Request, host, port string) (dest, bool) {
	d, err := s.check(r.Context(), host, port)
	var refused *refusedError
	switch {
	case errors.As(err, &refused):
		s.refuse(w, r.Method, net.JoinHostPort(host, port), refused)
		return dest{}, false
	case err != nil:
		http.Error(w, "abox secrets proxy: could not reach "+net.JoinHostPort(host, port), http.StatusBadGateway)
		return dest{}, false
	}
	return d, true
}

// refuse logs the host and port, never a path.
func (s *Server) refuse(w http.ResponseWriter, method, target string, e *refusedError) {
	s.logf("refused %s %s: %v", method, target, e)
	http.Error(w, "abox secrets proxy: refused: "+e.Error(), http.StatusForbidden)
}

func (s *Server) dialUpstream(ctx context.Context, _, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	d, ok := ctx.Value(destKey{}).(dest)
	if !ok || !strings.EqualFold(d.host, host) || d.port != port {
		if d, err = s.check(ctx, host, port); err != nil {
			return nil, err
		}
	}
	return s.dialChecked(ctx, d)
}

func (s *Server) dialChecked(ctx context.Context, d dest) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	results := make(chan result, len(d.addrs))
	started, pending := 0, 0
	next := func() {
		addr := net.JoinHostPort(d.addrs[started].String(), d.port)
		started++
		pending++
		go func() {
			conn, err := s.cfg.Dial(ctx, "tcp", addr)
			results <- result{conn, err}
		}()
	}
	next()
	timer := time.NewTimer(fallbackDelay)
	defer timer.Stop()
	var firstErr error
	for pending > 0 {
		select {
		case res := <-results:
			pending--
			if res.err == nil {
				go func(n int) {
					for ; n > 0; n-- {
						if late := <-results; late.err == nil {
							_ = late.conn.Close()
						}
					}
				}(pending)
				return res.conn, nil
			}
			if firstErr == nil {
				firstErr = res.err
			}
			if started < len(d.addrs) {
				next()
				timer.Reset(fallbackDelay)
			}
		case <-timer.C:
			if started < len(d.addrs) {
				next()
				timer.Reset(fallbackDelay)
			}
		}
	}
	return nil, firstErr
}

// ownAddrs: the box's addresses, re-read when older than ownLife; on a read failure the last ones stay.
func (s *Server) ownAddrs() map[netip.Addr]bool {
	now := s.cfg.Now()
	s.ownMu.Lock()
	defer s.ownMu.Unlock()
	if age := now.Sub(s.ownAt); !s.ownAt.IsZero() && age >= 0 && age < ownLife {
		return s.own
	}
	s.ownAt = now
	addrs, err := s.cfg.OwnAddrs()
	if err != nil {
		if !s.ownFailing {
			s.logf("could not read the box's own addresses: %v (loopback and local network destinations are refused all the same)", err)
		}
		s.ownFailing = true
		return s.own
	}
	s.ownFailing = false
	own := make(map[netip.Addr]bool, len(addrs))
	for _, a := range addrs {
		own[a.WithZone("").Unmap()] = true
	}
	s.own = own
	return own
}

func lookupNetIP(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// procOwnAddrs reads /proc (fib_trie, if_inet6): the proxy's unit allows no netlink, so InterfaceAddrs fails.
func procOwnAddrs() ([]netip.Addr, error) { return readOwnAddrs(sys.OSFS{}.ReadFile) }

func readOwnAddrs(read func(string) ([]byte, error)) ([]netip.Addr, error) {
	v4, err := read("/proc/self/net/fib_trie")
	if err != nil {
		return nil, err
	}
	out := parseFibTrie(v4)
	v6, err := read("/proc/self/net/if_inet6")
	switch {
	case err == nil:
		out = append(out, parseIfInet6(v6)...)
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	return out, nil
}

func parseFibTrie(data []byte) []netip.Addr {
	var out []netip.Addr
	var leaf netip.Addr
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) == 2 && f[0] == "|--":
			leaf, _ = netip.ParseAddr(f[1])
		case len(f) >= 2 && f[0] == "+--":
			leaf = netip.Addr{}
		case len(f) == 3 && f[0] == "/32" && f[2] == "LOCAL" && leaf.Is4():
			out = append(out, leaf)
		}
	}
	return out
}

func parseIfInet6(data []byte) []netip.Addr {
	var out []netip.Addr
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || len(f[0]) != 32 {
			continue
		}
		raw, err := hex.DecodeString(f[0])
		if err != nil {
			continue
		}
		out = append(out, netip.AddrFrom16([16]byte(raw)))
	}
	return out
}
