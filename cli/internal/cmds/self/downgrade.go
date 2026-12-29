package self

import (
	"context"
	"errors"
	"fmt"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/remote"
)

// downgradeBoxFirst takes the box down to want before this machine's abox. The box refuses what the older release
// cannot keep (a project, a session folder) before it changes anything, and this machine's abox then stays as it is,
// so it still knows the commands that fix the refusal. Only a box that went down replaces this machine's abox.
func downgradeBoxFirst(ctx context.Context, e, raw *cli.Env, r *updateRequest, src *remote.ReleaseReader, want string,
	upgradeBox BoxUpgrader) (cli.Result, error) {
	if upgradeBox == nil {
		return nil, errors.New("this build cannot upgrade a box")
	}
	res, err := upgradeBox(ctx, raw, remote.UpgradeTo{Version: want, Reader: src, Yes: r.yes})
	if err != nil {
		return nil, err
	}
	if _, err := updateBinary(ctx, e, src, want, false); err != nil {
		return nil, fmt.Errorf("%w. %s runs abox %s, and this machine's abox is still %s. Run abox update --version %s --client-only to replace it",
			err, e.BoxName, want, buildinfo.Version, want)
	}
	return res, nil
}
