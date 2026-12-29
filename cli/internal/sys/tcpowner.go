package sys

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net/netip"
	"strconv"
	"strings"
)

// TCPOwner: the uid owning the TCP socket client to server (/proc/self/net/tcp*: the proxy shares the host's netns).
func TCPOwner(files FS, client, server netip.AddrPort) (uint32, error) {
	found := false
	var uid uint32
	for _, table := range []string{"/proc/self/net/tcp", "/proc/self/net/tcp6"} {
		data, err := files.ReadFile(table)
		if err != nil {
			continue
		}
		found = true
		if u, ok := tcpOwnerIn(data, client, server); ok {
			return u, nil
		}
	}
	if !found {
		return uid, errors.New("no TCP table to tell the caller (/proc/self/net/tcp)")
	}
	return uid, errors.New("the caller's socket is not in the TCP table")
}

func tcpOwnerIn(table []byte, client, server netip.AddrPort) (uint32, bool) {
	want := func(field string, ap netip.AddrPort) bool {
		got, ok := parseProcAddr(field)
		return ok && got.Port() == ap.Port() && got.Addr().Unmap() == ap.Addr().Unmap()
	}
	for _, line := range strings.Split(string(table), "\n") {
		f := strings.Fields(line)
		if len(f) < 8 || !strings.HasSuffix(f[0], ":") {
			continue
		}
		if want(f[1], client) && want(f[2], server) {
			uid, err := strconv.ParseUint(f[7], 10, 32)
			if err != nil {
				return 0, false
			}
			return uint32(uid), true
		}
	}
	return 0, false
}

func parseProcAddr(field string) (netip.AddrPort, bool) {
	addrHex, portHex, ok := strings.Cut(field, ":")
	if !ok || (len(addrHex) != 8 && len(addrHex) != 32) {
		return netip.AddrPort{}, false
	}
	raw, err := hex.DecodeString(addrHex)
	if err != nil {
		return netip.AddrPort{}, false
	}
	port, err := strconv.ParseUint(portHex, 16, 16)
	if err != nil {
		return netip.AddrPort{}, false
	}
	b := make([]byte, len(raw))
	for i := 0; i < len(raw); i += 4 {
		binary.NativeEndian.PutUint32(b[i:], binary.BigEndian.Uint32(raw[i:]))
	}
	addr, _ := netip.AddrFromSlice(b)
	return netip.AddrPortFrom(addr, uint16(port)), true
}
