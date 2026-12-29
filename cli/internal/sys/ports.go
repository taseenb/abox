package sys

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
)

// The host's listening TCP sockets (/proc/net/tcp, tcp6); under ABOX_ROOT the sandbox's tables.

const listenState = "0A"

type Listener struct {
	Addr string
	Port int
}

func Listeners(files FS, root string) []Listener {
	var out []Listener
	for _, table := range []string{"tcp", "tcp6"} {
		f, err := files.Open(filepath.Join(root, "/proc/net", table))
		if err != nil {
			continue
		}
		out = append(out, parseTable(f)...)
		_ = f.Close()
	}
	return out
}

func parseTable(r io.Reader) []Listener {
	var out []Listener
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 64<<10)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 || f[3] != listenState || !strings.HasSuffix(f[0], ":") {
			continue // the header, another state, a torn line
		}
		if l, ok := parseLocal(f[1]); ok {
			out = append(out, l)
		}
	}
	return out
}

func parseLocal(field string) (Listener, bool) {
	addrHex, portHex, ok := strings.Cut(field, ":")
	if !ok || len(portHex) != 4 || (len(addrHex) != 8 && len(addrHex) != 32) {
		return Listener{}, false
	}
	port, err := strconv.ParseUint(portHex, 16, 16)
	if err != nil {
		return Listener{}, false
	}
	raw, err := hex.DecodeString(addrHex)
	if err != nil {
		return Listener{}, false
	}
	// each word is the number its four bytes make in this machine's order (0100007F little-endian is 127.0.0.1)
	ip := make([]byte, len(raw))
	for i := 0; i < len(raw); i += 4 {
		binary.NativeEndian.PutUint32(ip[i:], binary.BigEndian.Uint32(raw[i:i+4]))
	}
	addr, _ := netip.AddrFromSlice(ip) // a mapped address stays IPv6 (::ffff:a.b.c.d, as ss)
	host := addr.String()
	if addr.Is6() {
		host = "[" + host + "]"
	}
	return Listener{Addr: host + ":" + strconv.Itoa(int(port)), Port: int(port)}, true
}

func portNumber(port string) (int, bool) {
	n, err := strconv.Atoi(port)
	return n, err == nil && n >= 1 && n <= 65535 && strconv.Itoa(n) == port
}

func PortInUse(files FS, root, port string) bool {
	return len(ListeningOn(files, root, port)) > 0
}

func ListeningOn(files FS, root, port string) []string {
	n, ok := portNumber(port)
	if !ok {
		return nil
	}
	var addrs []string
	for _, l := range Listeners(files, root) {
		if l.Port == n {
			addrs = append(addrs, l.Addr)
		}
	}
	return addrs
}
