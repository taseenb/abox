package apply

import (
	"io"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Test-only helpers (the dead-code guard: no production code reaches them).

func (b *Box) asService(stdout, stderr io.Writer, args ...string) (sys.Result, error) {
	return b.asAccount(b.P.User, b.P.UID, b.P.Home, stdout, stderr, args...)
}

func (b *Box) forgetAgents() { b.agents = nil }
