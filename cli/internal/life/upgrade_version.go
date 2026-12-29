package life

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
)

// For the update from 0.43.1, the oldest release that a box updates from: an older one reinstalls.
const updatesFrom = "0.43.1"

// RefuseTooOld refuses a box whose installed release (its tree's VERSION, VersionOf) is older than updatesFrom; a -dev
// of it passes, and so does anything later. A VERSION that is no release is refused too.
func RefuseTooOld(installed string) error {
	have, ok := releaseNumbers(installed)
	want, _ := releaseNumbers(updatesFrom)
	if !ok || slices.Compare(have, want) < 0 {
		return fmt.Errorf("this box runs abox %s, and this release upgrades only from %s. Reinstall: run sudo abox uninstall, then install again", installed, updatesFrom)
	}
	return nil
}

// releaseNumbers: MAJOR.MINOR.PATCH of a release (its -suffix aside).
func releaseNumbers(v string) ([]int, bool) {
	core, _, _ := strings.Cut(strings.TrimSpace(v), "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return nil, false
	}
	out := make([]int, 3)
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}

// The oldest release that a box goes down to.
const downTo = "0.44.0"

// refuseBelowFloor refuses an update to a release, or a -dev build, below downTo (a -dev of downTo passes). A version
// that is no release passes: a test build's, or one the target's own checks refuse. The refusal names the series of the
// running release.
func refuseBelowFloor(running, to string) error {
	if _, suffix, _ := strings.Cut(strings.TrimSpace(to), "-"); suffix != "" && suffix != "dev" {
		return nil
	}
	want, ok := releaseNumbers(to)
	floor, _ := releaseNumbers(downTo)
	if ok && slices.Compare(want, floor) < 0 {
		return fmt.Errorf("%s goes down only to %s. Run abox update --version %s", seriesOf(running), downTo, downTo)
	}
	return nil
}

// seriesOf: "abox 0.N" for a release or a -dev build of one, "This release" for anything else (a test build's).
func seriesOf(version string) string {
	release, _, _ := strings.Cut(strings.TrimSpace(version), "-")
	if n, ok := releaseNumbers(release); ok {
		return fmt.Sprintf("abox %d.%d", n[0], n[1])
	}
	return "This release"
}

// refuseRunInFlight refuses an update while agentd runs a run (any phase but waiting: a waiting run holds no slot, no
// session and no worktree, and the runner's start takes it up again). The installed release runs it before a hand-over,
// so it covers the way down too; a dry run is refused the same.
func (u *Upgrade) refuseRunInFlight() error {
	if apply.RunsInFlightOn(u.Ctx, u.S.Runner, u.P) > 0 {
		return errors.New("A run is in flight. Wait for it, or run sudo abox stop TASK, then upgrade.")
	}
	return nil
}
