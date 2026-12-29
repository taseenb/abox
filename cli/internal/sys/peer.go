package sys

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
)

// PeerGone: a write failed because its reader had gone (EPIPE, ECONNRESET).
func PeerGone(err error) bool {
	return errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)
}

// RequestPeers: r's two ends, the client's address and the server's (the local address r came in on).
func RequestPeers(r *http.Request) (client, server netip.AddrPort, err error) {
	client, err = netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return client, server, err
	}
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return client, server, errors.New("no local address")
	}
	server, err = netip.ParseAddrPort(local.String())
	return client, server, err
}

func UnitOfCgroup(text string) string {
	var unified, named string
	for _, line := range strings.Split(text, "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		switch {
		case parts[0] == "0" && parts[1] == "":
			unified = parts[2]
		case parts[1] == "name=systemd":
			named = parts[2]
		}
	}
	// a hybrid hierarchy leaves the unified line at "/" and keeps the service in systemd's own
	for _, path := range []string{unified, named} {
		for _, elem := range strings.Split(path, "/") {
			if strings.HasSuffix(elem, ".service") {
				return elem
			}
		}
	}
	return ""
}
