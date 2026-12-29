package sys

import (
	"errors"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
)

// ListenOwners: the uid of each listening TCP socket that a connection to addr reaches (/proc/self/net/tcp, tcp6): a
// listener on addr itself, or on the wildcard address of addr's port. None when nothing listens there.
func ListenOwners(files FS, addr netip.AddrPort) ([]uint32, error) {
	found := false
	var out []uint32
	for _, table := range []string{"/proc/self/net/tcp", "/proc/self/net/tcp6"} {
		data, err := files.ReadFile(table)
		if err != nil {
			continue
		}
		found = true
		uids, err := listenOwnersIn(data, addr)
		if err != nil {
			return nil, err
		}
		out = append(out, uids...)
	}
	if !found {
		return nil, errors.New("no TCP table to tell a listener's owner (/proc/self/net/tcp)")
	}
	return out, nil
}

// RootedProc reads ListenOwners' tables under Root: /proc/self/net is /proc/net on a box (Root ""), and a test root has
// its own.
type RootedProc struct {
	FS
	Root string
}

func (r RootedProc) ReadFile(path string) ([]byte, error) {
	if rest, ok := strings.CutPrefix(path, "/proc/self/net/"); ok {
		path = filepath.Join("/", r.Root, "proc", "net", rest)
	}
	return r.FS.ReadFile(path)
}

func listenOwnersIn(table []byte, addr netip.AddrPort) ([]uint32, error) {
	var out []uint32
	for _, line := range strings.Split(string(table), "\n") {
		f := strings.Fields(line)
		if len(f) < 8 || !strings.HasSuffix(f[0], ":") || f[3] != listenState {
			continue
		}
		local, ok := parseProcAddr(f[1])
		if !ok || local.Port() != addr.Port() {
			continue
		}
		if a := local.Addr().Unmap(); a != addr.Addr().Unmap() && !a.IsUnspecified() {
			continue
		}
		uid, err := strconv.ParseUint(f[7], 10, 32)
		if err != nil {
			return nil, errors.New("a listener's owner in the TCP table is not a number")
		}
		out = append(out, uint32(uid))
	}
	return out, nil
}
