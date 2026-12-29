package sessioncmd

import (
	"context"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
)

// pick asks which unit on the terminal (cli.PickUnit), each row's note its folder's (unitNote), verb the command the
// person ran: its refusal without a terminal names the units and the command to run.
func pick(ctx context.Context, e *cli.Env, f *facts, verb string) (string, error) {
	return cli.PickUnit(ctx, e, f.Config, "Which project or repository?", verb, func(ctx context.Context, u box.SessionUnit) string {
		return unitNote(ctx, e, f, u)
	})
}

// noteAccount: the person's account and environment the notes read the folders with.
func (f *facts) noteAccount() cli.NoteAccount {
	return cli.NoteAccount{Dev: f.Dev, Environ: f.Environ}
}

// unitNote: the row's note (cli.UnitNote): "not opened yet", or the folder's branch and pending changes.
func unitNote(ctx context.Context, e *cli.Env, f *facts, u box.SessionUnit) string {
	return cli.UnitNote(ctx, e, f.noteAccount(), u)
}
