package session

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/taseenb/abox/cli/internal/box"
)

// tuiUnitSuffix is a session unit's random part (a test's is fixed).
var tuiUnitSuffix = randomSuffix

func randomSuffix() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// TUIUnit is a session's TUI unit, under the person's prefix (box.DevUnitPrefix): uninstall's and the way down's stop
// of abox-dev-* ends an open session.
func TUIUnit(harness string) string {
	return tuiUnitPrefix(harness) + tuiUnitSuffix() + ".service"
}

// tuiUnitPrefix: every TUI unit of harness's sessions starts with it.
func tuiUnitPrefix(harness string) string {
	return box.DevUnitPrefix + "session-" + harness + "-"
}
