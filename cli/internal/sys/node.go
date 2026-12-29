package sys

import (
	"context"
	"fmt"
	"slices"
)

// RunNode runs node, npm or tsx as root with a temporary folder of its own. npm and tsx keep compiled code in the
// temporary folder and run what they find there, so root never uses one that another account can write.
func RunNode(ctx context.Context, s Session, c Cmd) (Result, error) {
	tmp, err := s.FS.MkdirTemp("", "abox-node-*") // 0700
	if err != nil {
		return Result{}, fmt.Errorf("cannot run %s: no temporary folder: %w", c.Name, err)
	}
	defer func() { _ = s.FS.RemoveAll(tmp) }()
	c.Env = append(slices.Clone(c.Env), "TMPDIR="+tmp, "TSX_DISABLE_CACHE=1")
	return s.Runner.Run(ctx, c)
}
