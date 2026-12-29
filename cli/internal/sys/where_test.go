package sys

import (
	"net/netip"
	"testing"
)

func TestWhereAnAddressIs(t *testing.T) {
	vms := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("fd07::/64")}
	for addr, want := range map[string]string{
		"127.0.0.1": WhereHere, "::1": WhereHere, "192.0.2.4": WhereHere, "fd07::2": WhereHere, "::ffff:192.0.2.4": WhereHere,
		"192.168.1.9": WhereNetwork, "10.0.0.7": WhereNetwork, "172.16.3.1": WhereNetwork, "fe80::1%en0": WhereNetwork, "fd08::2": WhereNetwork,
		"203.0.113.9": WhereCloud, "2a01:4f8::1": WhereCloud, "100.101.2.3": "", "0.0.0.0": "", "224.0.0.1": "",
	} {
		if got := whereIs(netip.MustParseAddr(addr), vms); got != want {
			t.Errorf("%s: %q, want %q", addr, got, want)
		}
	}
	for name, want := range map[string]bool{"bridge100": true, "virbr0": true, "vmnet8": true, "en0": false, "bridge0": false, "utun3": false, "eth0": false} {
		if vmNet(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}
