package engine

import (
	"fmt"
	"slices"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A service that starts on use (a harness's, ext.StartsOnUse): the converge starts its socket and never the
// service; it restarts a changed one only while it runs (an idle one reads its inputs when its socket starts it), and
// asks its /health only when it or its socket changed, so a converge that changed nothing leaves an idle harness idle.

// startOnUse settles on-use service u once its sockets started: a changed one that runs restarts (or its restart is
// owed to the runs).
func (e *Extensions) startOnUse(m *ext.Manifest, u string, changed []string) error {
	if !slices.Contains(changed, u) || sys.Systemctl(e.Ctx, e.S.Runner, "is-active", "--quiet", u) != nil || e.owesProviderRestart(m, u) {
		return nil
	}
	if sys.Systemctl(e.Ctx, e.S.Runner, "restart", u) != nil {
		return e.stopped(fmt.Errorf("could not restart %s", u))
	}
	e.B.Restarted = append(e.B.Restarted, u)
	return nil
}

// healthOwed: the converge asks contract k's /health: always, but for an on-use provider whose service and socket are
// unchanged (asking would start it).
func healthOwed(m *ext.Manifest, k string, changed []string) bool {
	unit := m.ProviderUnit(k)
	if !m.Socketed(k) || !m.OnUseUnit(unit) {
		return true
	}
	return slices.Contains(changed, unit) || slices.Contains(changed, ext.SocketUnit(m.ID, k))
}
