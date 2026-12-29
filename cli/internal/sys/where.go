package sys

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"time"
)

// Where a machine is, by its address: on this computer (its loopback, or a VM's network), on a private network, or
// anywhere else. Empty: nobody knows.
const (
	WhereHere    = "here"
	WhereNetwork = "network"
	WhereCloud   = "cloud"
)

// vmNets: how the interfaces of this computer's own virtual networks are named.
var vmNets = []string{"bridge1", "vmnet", "vmenet", "vnic", "vboxnet", "virbr", "lxcbr", "lxdbr", "incusbr"}

// sharedNet is an operator's and a mesh VPN's range: the machine behind such an address can be anywhere.
var sharedNet = netip.MustParsePrefix("100.64.0.0/10")

// Where finds host's address, which may ask the name service, and says where it is.
func (OSNet) Where(ctx context.Context, host string) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addrs) == 0 {
		return ""
	}
	var vms []netip.Prefix
	all, _ := net.Interfaces()
	for _, one := range all {
		if !vmNet(one.Name) {
			continue
		}
		nets, _ := one.Addrs()
		for _, n := range nets {
			if p, err := netip.ParsePrefix(n.String()); err == nil {
				vms = append(vms, p.Masked())
			}
		}
	}
	return whereIs(addrs[0], vms)
}

func vmNet(name string) bool {
	for _, start := range vmNets {
		if strings.HasPrefix(name, start) {
			return true
		}
	}
	return false
}

func whereIs(addr netip.Addr, vms []netip.Prefix) string {
	addr = addr.Unmap().WithZone("")
	for _, n := range vms {
		if n.Contains(addr) {
			return WhereHere
		}
	}
	switch {
	case addr.IsLoopback():
		return WhereHere
	case addr.IsPrivate(), addr.IsLinkLocalUnicast():
		return WhereNetwork
	case sharedNet.Contains(addr), !addr.IsGlobalUnicast():
		return ""
	}
	return WhereCloud
}
