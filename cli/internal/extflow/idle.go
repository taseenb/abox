package extflow

import (
	"context"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Words: the unit's state as the views say it.
func (u Unit) Words() string {
	if u.Idle {
		return apply.IdleWords
	}
	return u.State
}

// unitOf: unit u's state, as systemd says it; an idle harness's service is no problem, and nothing asks it.
func unitOf(ctx context.Context, b *apply.Box, u string) Unit {
	st := sys.SystemctlWord(ctx, b.S.Runner, "is-active", u)
	if st == "" {
		st = "unknown"
	}
	return Unit{Name: u, State: st, Idle: st == "inactive" && apply.IdleOnUse(ctx, b.S.Runner, b.S.FS, b.P, u)}
}
