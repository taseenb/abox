package ext

import (
	"slices"
	"strings"
	"testing"
)

const (
	closedList = "127.0.0.0/8 ::1/128 169.254.0.0/16 fe80::/10 224.0.0.0/4 ff00::/8 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 100.64.0.0/10 255.255.255.255/32 fc00::/7"
	resolvers  = "127.0.0.53 192.168.1.1"
)

// A networked service or op, and the catalog's online call, reach no private range, loopback, link-local or multicast
// address. The box's name servers are open by their own address. A hook has no network at all.
func TestTheLocalNetworkIsClosed(t *testing.T) {
	m, in := renderManifest(t, `{"id": "svc-net", "version": "1.0.0", "name": "Net", "description": "A case.",
  "services": {"web": {"run": ["/usr/bin/serve"], "network": true}},
  "ops": {"ask": {"summary": "Ask", "run": ["/usr/bin/ask"], "network": true}}}`)
	s := SandboxOf(boxPaths(t, ""), m, SandboxHost{Resolvers: []string{"127.0.0.53", "192.168.1.1"}})
	in.Sandbox = &s
	units, err := m.RenderAll(in)
	if err != nil {
		t.Fatal(err)
	}
	unit := func(name string) []string { return strings.Split(units[m.UnitBase(name)+".service"], "\n") }
	op := func(name string) []string {
		return m.OpProperties(name, "abox-op-x.service", s, "/etc/credstore.encrypted")
	}
	for name, c := range map[string]struct {
		props []string
		allow string
	}{
		"a service": {unit("web"), resolvers},
		"an op":     {op("ask"), resolvers},
		"the call": {SandboxCallProfile(30, CallSandbox{Network: true, Resolvers: []string{"127.0.0.53", "192.168.1.1"}}),
			resolvers + " " + CallLoopback},
	} {
		if deny, allow := prop(c.props, "IPAddressDeny"), prop(c.props, "IPAddressAllow"); deny != closedList || allow != c.allow {
			t.Errorf("%s: deny %q allow %q, want %q and %q", name, deny, allow, closedList, c.allow)
		}
		if slices.Contains(c.props, "PrivateNetwork=yes") {
			t.Errorf("%s has a network of its own", name)
		}
	}
	if hook := SandboxProfile(m, s); !slices.Contains(hook, "PrivateNetwork=yes") || prop(hook, "IPAddressAllow") != "" {
		t.Errorf("a hook: %q", hook)
	}
}

// The name servers that are systemd-resolved's stubs or in the private ranges, once each, sorted; never another
// loopback, a link-local (169.254.169.254 is also a cloud's metadata service) or public one.
func TestOpenResolvers(t *testing.T) {
	conf := "nameserver 192.168.1.1\nnameserver 127.0.0.53\nnameserver 127.0.0.1\nnameserver 10.0.0.2\nnameserver 100.100.100.100\nnameserver fd00::1%eth0\n" +
		"nameserver fe80::1%eth0\nnameserver 169.254.169.254\nnameserver 1.1.1.1\nnameserver 192.168.1.1\nnameserver x 10.0.0.9\n" +
		"#nameserver 10.0.0.3\nsearch lan\n"
	if got := OpenResolvers(conf); !slices.Equal(got, []string{"10.0.0.2", "100.100.100.100", "127.0.0.53", "192.168.1.1", "fd00::1"}) {
		t.Errorf("%q", got)
	}
	if got := OpenResolvers("nameserver 1.1.1.1\n"); got != nil {
		t.Errorf("a box that asks no stub: %q", got)
	}
}
