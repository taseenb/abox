package extcmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/extsetup/setupcli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
)

// `abox ext words`: the command words the installed extensions declare (their manifests' commands), read from the
// installed manifests only. A client asks it once before it runs `abox WORD`: it keeps no table of its own.
func wordsCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"ext", "words"},
		Summary: "list installed extensions' command words",
		Where:   cli.OnBox,
		Remote:  cli.RemoteInteractive,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) > 0 {
			return nil, flow.Usagef("ext words takes no arguments")
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		// the record is 0644: a read that fails is said, never an empty list (a client would call its word unknown)
		if _, err := e.FS.ReadFile(p.Instance); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("cannot read the box's record of its extensions (%s): %v. Run sudo abox doctor", p.Instance, err)
		}
		out := &setupcli.Words{Words: []setupcli.Word{}}
		for _, id := range installedIDs(e, p) {
			if m := ops.InstalledManifest(e.FS, p, id); m != nil && m.Commands != nil {
				out.Words = append(out.Words, setupcli.WordOf(m))
			}
		}
		return out, nil
	})
}
