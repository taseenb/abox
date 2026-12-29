package session

import (
	"context"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

// One server serves every session of the harness: a restart for a changed input would end the TUI another terminal has
// attached to it, in the middle of its work. While one is attached, the server keeps running with what it started
// with, and the next session opened with none attached starts it again.

// KeptServerWarning is the warning a session opens with when its server (of the harness named name) kept an earlier
// start.
func KeptServerWarning(name string) string {
	return "the " + name + " server keeps its earlier configuration while another session is attached to " +
		"it. Open a session again when no other is open to use the new one"
}

// Attached: a TUI unit of harness id's sessions (TUIUnit's) is active: a session of it is open. A session opening asks
// before its own runs, so one found is another's; ext remove asks before it removes the harness. An answer systemctl
// cannot give counts as none.
func Attached(ctx context.Context, run sys.Runner, id string) bool { return Open(ctx, run, id) > 0 }

// Open: how many sessions of harness id are open (its TUI units active, Attached's rule); an answer systemctl cannot
// give counts none.
func Open(ctx context.Context, run sys.Runner, id string) int {
	res, err := run.Run(ctx, sys.Cmd{Name: "systemctl", Args: []string{"list-units", "--type=service", "--state=active",
		"--plain", "--no-legend", tuiUnitPrefix(id) + "*.service"}})
	if err != nil || res.ExitCode != 0 {
		return 0
	}
	n := 0
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), tuiUnitPrefix(id)) {
			n++
		}
	}
	return n
}
