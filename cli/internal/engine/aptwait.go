package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

const (
	aptWaitFor = 15 * time.Minute
	aptPoll    = 2 * time.Second
)

// WaitForApt waits up to aptWaitFor for an apt or dpkg holding its locks (an unattended upgrade; needrestart may
// restart abox's units under it), saying who. A signal ends the wait with sys.ErrInterrupted, nothing changed.
func WaitForApt(busy func() (sys.AptHolder, bool), sleep func(time.Duration), stop context.Context,
	say func(format string, args ...any)) error {
	h, held := busy()
	if !held {
		return nil
	}
	say("waiting for apt or dpkg to finish (%s)", h)
	for waited := time.Duration(0); held; {
		if stop != nil && stop.Err() != nil {
			return sys.ErrInterrupted
		}
		if waited >= aptWaitFor {
			return fmt.Errorf("apt or dpkg is still running after %d minutes (%s). Nothing was changed except this run's log. "+
				"Run the command again once apt is done",
				int(aptWaitFor/time.Minute), h)
		}
		sleep(aptPoll)
		waited += aptPoll
		if h, held = busy(); held && waited%time.Minute == 0 && waited < aptWaitFor {
			say("still waiting for apt or dpkg after %d minute(s) (%s)", int(waited/time.Minute), h)
		}
	}
	say("apt and dpkg are done")
	return nil
}
