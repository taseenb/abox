package ask_test

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// An idle harness: the facts say "idle (starts on use)", from systemd alone; with its socket down it is inactive.
func TestTheFactsSayAnIdleHarness(t *testing.T) {
	w := newWorld(t)
	unit, socket := harnessUnit(t), "active"
	w.s.Runner.(*systest.FakeRunner).OnFirst(func(c sys.Cmd) bool { return c.Name == "systemctl" && c.Args[0] == "show" }).Responds(func(c sys.Cmd) sys.Result {
		return systest.ShowStates(c, func(u string) (string, string) {
			switch {
			case u == unit:
				return "inactive", "static"
			case strings.HasSuffix(u, ".socket"):
				return socket, "enabled"
			}
			return "active", "enabled"
		})
	})
	if got := w.build("why", false, nil); !strings.Contains(got, "  "+unit+": idle (starts on use)\n") {
		t.Errorf("an idle harness:\n%s", got)
	}
	socket = "inactive"
	if got := w.build("why", false, nil); !strings.Contains(got, "  "+unit+": inactive\n") {
		t.Errorf("an inactive harness whose socket is down:\n%s", got)
	}
}
