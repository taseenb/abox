package box

import (
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// The one list of the addresses that are the box's or its local network's: the extensions' sandbox, the Compose scan,
// the secrets proxy and the configuration's check read it, and a test holds config/firewall.nft to it.
var (
	// OwnRanges: the box itself, link-local (a cloud's metadata service) and multicast.
	OwnRanges = []string{"127.0.0.0/8", "::1/128", "169.254.0.0/16", "fe80::/10", "224.0.0.0/4", "ff00::/8"}
	// LANRanges: the private ranges (the local network, the containers' bridges, the box's own address) and the broadcast.
	LANRanges = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "255.255.255.255/32", "fc00::/7"}
)

// ClosedAddress: in OwnRanges or LANRanges; an IPv4-mapped address counts as its IPv4.
func ClosedAddress(addr netip.Addr) bool {
	addr = addr.Unmap().WithZone("")
	return addr.IsUnspecified() || slices.ContainsFunc(slices.Concat(OwnRanges, LANRanges), func(p string) bool {
		return netip.MustParsePrefix(p).Contains(addr)
	})
}

// localNames: the endings of names that a local network gives.
var localNames = []string{".local", ".localhost", ".lan", ".internal", ".home.arpa"}

// LocalHost: host is a ClosedAddress, or a name of the box or of its local network.
func LocalHost(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		return ClosedAddress(addr)
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return !strings.Contains(host, ".") || slices.ContainsFunc(localNames, func(end string) bool { return strings.HasSuffix(host, end) })
}

// loopbackHost: host is the box itself, by localhost or a loopback address (0.0.0.0 leads there too).
func loopbackHost(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Unmap().IsLoopback() || addr.IsUnspecified()
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "localhost" || strings.HasSuffix(host, ".localhost")
}

const lanURLMessage = "is on the local network, which the agents and the sessions do not reach: use a server on the internet, or one on this box at 127.0.0.1"

// baseURLProblem: why provider id may not have this base URL, "" when it may: it holds a user or a password, or its
// host is on the local network and not the box itself.
func baseURLProblem(base any, id string) string {
	s, _ := base.(string)
	if URLHasUserinfo(s) {
		return UserinfoMessage + ". Run sudo abox provider login " + id
	}
	if u, err := url.Parse(s); err == nil && u.Hostname() != "" && LocalHost(u.Hostname()) && !loopbackHost(u.Hostname()) {
		return lanURLMessage
	}
	return ""
}
