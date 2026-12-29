package sys

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const tcpHeader = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"

func tcpLine(n int, local, state string) string {
	return "   " + string(rune('0'+n)) + ": " + local + " 00000000:0000 " + state +
		" 00000000:00000000 00:00000000 00000000  1000        0 12345 1 0000000000000000 100 0 0 10 0\n"
}

func writeTables(t *testing.T, root, tcp, tcp6 string) {
	t.Helper()
	dir := filepath.Join(root, "proc", "net")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if tcp != "" {
		if err := os.WriteFile(filepath.Join(dir, "tcp"), []byte(tcp), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if tcp6 != "" {
		if err := os.WriteFile(filepath.Join(dir, "tcp6"), []byte(tcp6), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestListenersReadTheKernelsTables(t *testing.T) {
	var probe [4]byte
	binary.NativeEndian.PutUint32(probe[:], 1)
	if probe[0] != 1 {
		t.Skip("the recorded lines are a little-endian machine's")
	}
	root := t.TempDir()
	writeTables(t, root,
		tcpHeader+
			tcpLine(0, "0100007F:22B8", "0A")+ // 127.0.0.1:8888
			tcpLine(1, "00000000:C0E5", "0A")+ // 0.0.0.0:49381
			tcpLine(2, "0100007F:270F", "01")+ // an established connection from port 9999: not a listener
			"   3: 0100007F:22\n"+ // torn
			tcpLine(4, "0100007F:C0E5", "0A"), // 127.0.0.1:49381
		tcpHeader+
			tcpLine(0, "00000000000000000000000000000000:C0E5", "0A")+ // [::]:49381
			tcpLine(1, "00000000000000000000000001000000:270F", "0A")+ // [::1]:9999
			tcpLine(2, "0000000000000000FFFF00000100007F:22B8", "0A")) // [::ffff:127.0.0.1]:8888
	var got []string
	for _, l := range Listeners(OSFS{}, root) {
		got = append(got, l.Addr)
	}
	want := "127.0.0.1:8888 0.0.0.0:49381 127.0.0.1:49381 [::]:49381 [::1]:9999 [::ffff:127.0.0.1]:8888"
	if strings.Join(got, " ") != want {
		t.Errorf("Listeners:\n got %s\nwant %s", strings.Join(got, " "), want)
	}
	if got := strings.Join(ListeningOn(OSFS{}, root, "49381"), " "); got != "0.0.0.0:49381 127.0.0.1:49381 [::]:49381" {
		t.Errorf("ListeningOn = %q", got)
	}
	if !PortInUse(OSFS{}, root, "9999") || !PortInUse(OSFS{}, root, "8888") || PortInUse(OSFS{}, root, "888") || PortInUse(OSFS{}, root, "2222") {
		t.Error("PortInUse does not compare the port")
	}
}

func TestAPortThatIsNotANumberIsNeverInUse(t *testing.T) {
	root := t.TempDir()
	// 127.0.0.1 as the kernel prints it on this machine: its four bytes read as a number in this machine's order
	local := fmt.Sprintf("%08X:2280", binary.NativeEndian.Uint32([]byte{127, 0, 0, 1})) // port 8832
	writeTables(t, root, tcpHeader+tcpLine(0, local, "0A"), "")
	if !PortInUse(OSFS{}, root, "8832") {
		t.Fatal("the listener was not read")
	}
	for _, port := range []string{"88.2", "883.", "(", "", "08832", "+8832", "0", "65536", "-1"} {
		if PortInUse(OSFS{}, root, port) {
			t.Errorf("%q is in use", port)
		}
	}
}

func TestNoTablesNoListeners(t *testing.T) {
	root := t.TempDir()
	if l := Listeners(OSFS{}, root); len(l) != 0 {
		t.Errorf("%v", l)
	}
	writeTables(t, root, tcpHeader, "")
	if PortInUse(OSFS{}, root, "8888") {
		t.Error("an empty table has a listener")
	}
}

// A size cap once made a busy host's listeners vanish, so a taken port read as free.
func TestABigTableIsReadWhole(t *testing.T) {
	root := t.TempDir()
	var b strings.Builder
	b.WriteString(tcpHeader)
	established := tcpLine(0, fmt.Sprintf("%08X:1F90", binary.NativeEndian.Uint32([]byte{127, 0, 0, 1})), "01")
	for b.Len() < 6<<20 {
		b.WriteString(established)
	}
	b.WriteString(tcpLine(0, fmt.Sprintf("%08X:22B8", binary.NativeEndian.Uint32([]byte{127, 0, 0, 1})), "0A"))
	writeTables(t, root, b.String(), "")
	if !PortInUse(OSFS{}, root, "8888") || PortInUse(OSFS{}, root, "8080") {
		t.Error("a listener after 6 MiB of other sockets was not read")
	}
}
