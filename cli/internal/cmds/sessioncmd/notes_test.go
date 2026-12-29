package sessioncmd

import (
	"context"

	"github.com/taseenb/abox/cli/internal/cli"
)

// gitStatus: the notes' git (cli.GitStatus) with the facts' account, as the picker's tests read it.
func gitStatus(ctx context.Context, e *cli.Env, f *facts, dir string) (string, int, error) {
	return cli.GitStatus(ctx, e, f.noteAccount(), dir)
}
