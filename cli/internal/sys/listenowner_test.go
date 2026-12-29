package sys

import (
	"errors"
	"net/netip"
	"slices"
	"testing"
)

func TestListenOwnersReadsTheListenersOnAnAddressOrItsWildcard(t *testing.T) {
	// 127.0.0.1:49384 listening (uid 1003), a connection it accepted (uid 1003, not a listener), 0.0.0.0:49384 (uid
	// 2000), 127.0.0.1:49383 (uid 0, another port); tcp6: [::]:49384 (uid 2001), [::1]:49384 (uid 2002, another address)
	tcp := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 0100007F:C0E8 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1003        0 1 1\n" +
		"   1: 0100007F:C0E8 0100007F:C350 01 00000000:00000000 00:00000000 00000000  1003        0 2 1\n" +
		"   2: 00000000:C0E8 00000000:0000 0A 00000000:00000000 00:00000000 00000000  2000        0 3 1\n" +
		"   3: 0100007F:C0E7 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 4 1\n"
	tcp6 := "  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 00000000000000000000000000000000:C0E8 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  2001        0 5 1\n" +
		"   1: 00000000000000000000000001000000:C0E8 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  2002        0 6 1\n"
	addr := netip.MustParseAddrPort("127.0.0.1:49384")
	if got, err := listenOwnersIn([]byte(tcp), addr); err != nil || !slices.Equal(got, []uint32{1003, 2000}) {
		t.Errorf("v4: %v %v", got, err)
	}
	if got, err := listenOwnersIn([]byte(tcp6), addr); err != nil || !slices.Equal(got, []uint32{2001}) {
		t.Errorf("v6: %v %v", got, err)
	}
	if got, err := listenOwnersIn([]byte(tcp), netip.MustParseAddrPort("127.0.0.1:49385")); err != nil || len(got) != 0 {
		t.Errorf("a free port: %v %v", got, err)
	}
	bad := "   0: 0100007F:C0E8 00000000:0000 0A 00000000:00000000 00:00000000 00000000  x        0 1 1\n"
	if _, err := listenOwnersIn([]byte(bad), addr); err == nil {
		t.Error("a torn owner was taken")
	}
}

// readsOf records the paths read through it.
type readsOf struct {
	FS
	paths []string
}

func (r *readsOf) ReadFile(path string) ([]byte, error) {
	r.paths = append(r.paths, path)
	return nil, errors.New("not here")
}

// A box's root is "": the table is /proc/net/tcp, never a path relative to the working folder. A test root has its own.
func TestRootedProcReadsTheRootsOwnTable(t *testing.T) {
	for root, want := range map[string]string{"": "/proc/net/tcp", "/tmp/w": "/tmp/w/proc/net/tcp"} {
		r := &readsOf{}
		_, _ = RootedProc{FS: r, Root: root}.ReadFile("/proc/self/net/tcp")
		if len(r.paths) != 1 || r.paths[0] != want {
			t.Errorf("root %q: read %q, want %q", root, r.paths, want)
		}
	}
}
