package harnesscmd

import (
	"context"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/diag"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
)

// statusCommand: `abox harness status [ID]`: each installed harness's block, the default first, from harness.status; ID
// (an id or its alias) or -v gives the blocks in full, with the doctor's rows about each. It reads only: no harness is
// asked, an idle one stays idle. A client decodes the box's answer and draws it.
func statusCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"harness", "status"},
		Args:    "[ID]",
		Summary: "show each harness: version, service, credential, activity",
		Long: "Without ID, a short block per harness; with ID or -v, every block in full. " +
			"It never starts an idle harness.",
		Examples: []string{
			"sudo abox harness status",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot | cli.NeedInstalled,
		Remote: cli.RemoteDecode,
		Decode: cli.DecodeAs[*diag.HarnessStatus],
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("harness status takes one harness id: %s", strings.Join(box.HarnessIDs(), ", "))
		}
		a := ops.HarnessStatusArgs{Checks: e.Verbose}
		if len(args) == 1 {
			id, known := box.HarnessWord(args[0])
			if !known {
				return nil, flow.Usagef("%s is not a harness. The harnesses: %s", args[0], strings.Join(box.HarnessIDs(), ", "))
			}
			a.ID, a.Checks = id, true
		}
		res, err := opverb.Do(ctx, e, "harness.status", a)
		if err != nil {
			return nil, err
		}
		return res.(*diag.HarnessStatus), nil
	})
}
