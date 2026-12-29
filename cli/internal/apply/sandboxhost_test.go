package apply

import (
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// PrivatePIDs= is rendered from systemd 257 (the first that has it), not before.
func TestPrivatePIDsFromSystemd257(t *testing.T) {
	for systemd, want := range map[int]bool{255: false, ext.PrivatePIDsSince - 1: false, ext.PrivatePIDsSince: true, 258: true} {
		if got := SandboxHostOf(box.Paths{}, systemd, "", nil, "").PrivatePIDs; got != want {
			t.Errorf("systemd %d: PrivatePIDs %v", systemd, got)
		}
	}
}
