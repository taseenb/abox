package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// A busy apt is waited for and said once with its holder; past the bound the wait fails naming it.
func TestWaitForApt(t *testing.T) {
	holder := sys.AptHolder{Lock: "/var/lib/dpkg/lock-frontend", Pid: 42, Name: "unattended-upgr"}
	run := func(busyFor int, stop context.Context) (string, int, error) {
		var out strings.Builder
		asked, slept := 0, 0
		busy := func() (sys.AptHolder, bool) {
			asked++
			return holder, busyFor < 0 || asked <= busyFor
		}
		err := WaitForApt(busy, func(d time.Duration) {
			if d != aptPoll {
				t.Errorf("slept %v", d)
			}
			slept++
		}, stop, func(format string, args ...any) { fmt.Fprintf(&out, format+"\n", args...) })
		return out.String(), slept, err
	}

	if out, slept, err := run(0, nil); err != nil || out != "" || slept != 0 {
		t.Errorf("free: %q %d %v", out, slept, err)
	}
	want := "waiting for apt or dpkg to finish (/var/lib/dpkg/lock-frontend is held by unattended-upgr (pid 42))\n" +
		"apt and dpkg are done\n"
	if out, slept, err := run(3, nil); err != nil || out != want || slept != 3 {
		t.Errorf("busy three times: %q %d %v", out, slept, err)
	}
	if out, _, err := run(int(time.Minute/aptPoll)+1, nil); err != nil ||
		strings.Count(out, "still waiting for apt or dpkg after 1 minute(s) (/var/lib/dpkg/lock-frontend is held") != 1 {
		t.Errorf("a minute: %q %v", out, err)
	}
	out, slept, err := run(-1, nil)
	if err == nil || !strings.Contains(err.Error(), "apt or dpkg is still running after 15 minutes (/var/lib/dpkg/lock-frontend is held by unattended-upgr (pid 42)). Nothing was changed except this run's log") ||
		slept != int(aptWaitFor/aptPoll) || strings.Count(out, "still waiting") != 14 {
		t.Errorf("forever: %d sleeps, %d lines, %v", slept, strings.Count(out, "still waiting"), err)
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if _, slept, err := run(-1, stopped); !errors.Is(err, sys.ErrInterrupted) || slept != 0 {
		t.Errorf("a signal: %d %v", slept, err)
	}
}
