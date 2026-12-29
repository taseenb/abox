//go:build linux

package sys

import (
	"net"
	"strconv"
	"testing"
)

func TestListenersReadTheRealKernel(t *testing.T) {
	want := map[string]bool{}
	for _, c := range []struct{ network, addr string }{{"tcp4", "127.0.0.1:0"}, {"tcp6", "[::1]:0"}} {
		ln, err := net.Listen(c.network, c.addr)
		if err != nil {
			if c.network == "tcp6" {
				t.Logf("no IPv6 loopback here: %v", err)
				continue
			}
			t.Fatal(err)
		}
		defer ln.Close()
		port := ln.Addr().(*net.TCPAddr).Port
		if c.network == "tcp4" {
			want["127.0.0.1:"+strconv.Itoa(port)] = true
		} else {
			want["[::1]:"+strconv.Itoa(port)] = true
		}
	}
	for _, l := range Listeners(OSFS{}, "") {
		delete(want, l.Addr)
	}
	if len(want) != 0 {
		t.Errorf("not found in /proc/net/tcp{,6}: %v", want)
	}
}
