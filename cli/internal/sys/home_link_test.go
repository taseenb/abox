package sys

import (
	"os"
	"path/filepath"
	"testing"
)

// A link inside the home to a file of the home is refused too (os.Root alone follows it; the open says O_NOFOLLOW).
func TestALinkInsideTheHomeIsNotFollowed(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, "ledger")
	if err := os.WriteFile(file, []byte("a line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("ledger", filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	h, err := OpenHome(home, -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if _, _, err := h.ReadRegular(file, 100); err != nil {
		t.Fatalf("the file itself: %v", err)
	}
	if data, _, err := h.ReadRegular(filepath.Join(home, "link"), 100); err == nil {
		t.Errorf("ReadRegular followed a link inside the home: %q", data)
	}
	if data, err := h.ReadRegularTail(filepath.Join(home, "link"), 16, 100, func([]byte) bool { return false }); err == nil {
		t.Errorf("ReadRegularTail followed a link inside the home: %q", data)
	}
}
