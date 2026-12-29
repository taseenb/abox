package extcmd

import (
	"context"
	"flag"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/jsonx"
	"github.com/taseenb/abox/cli/internal/ops"
)

type stageRequest struct {
	from, path, sourceJSON, forID string
	set                           []string
}

// stageCommand is the hidden `abox ext stage --from SOURCE|-`, the box's half of an outside add.
func stageCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "stage"},
		Summary: "(called by a client's ext add --from) stage an outside extension and answer what it would do",
		Where:   cli.OnBox,
		Needs:   cli.NeedRoot,
		Remote:  cli.RemotePassthrough,
		Hidden:  true,
	}, func(fs *flag.FlagSet, r *stageRequest) {
		fs.StringVar(&r.from, "from", "", "a folder, a zip or a git URL on the box, or `-` for a gzip tar on standard input")
		fs.StringVar(&r.path, "path", "", "with a git URL: the repository's folder `DIR` that holds the extension")
		fs.StringVar(&r.sourceJSON, "source-json", "", "with --from -: the client's {kind, location, ref, commit, digest}")
		fs.StringVar(&r.forID, "for", "", "the extension `ID` the tree updates")
		fs.Func("set", "an option, `KEY=VALUE` (repeatable)", func(s string) error {
			r.set = append(r.set, s)
			return nil
		})
	}, func(ctx context.Context, e *cli.Env, r *stageRequest, args []string) (cli.Result, error) {
		switch {
		case len(args) != 0:
			return nil, flow.Usagef("ext stage takes no arguments")
		case r.from == "":
			return nil, flow.Usagef("ext stage needs --from SOURCE|-")
		case r.path != "" && r.from == "-":
			return nil, flow.Usagef("--path works only with a git URL. A client's tree names it in --source-json")
		case (r.from == "-") != (r.sourceJSON != ""):
			return nil, flow.Usagef("--source-json and --from - go together")
		}
		req := ops.ExtStageArgs{From: r.from, Path: r.path, In: e.In, For: r.forID, Set: r.set}
		if r.sourceJSON != "" {
			var s extflow.Sent
			if err := jsonx.Strict([]byte(r.sourceJSON), &s); err != nil {
				return nil, printed(e, (*Staged)(extflow.Refused("--source-json is not the client's word on its source: "+err.Error())))
			}
			req.Sent = &ext.Source{V: 1, Kind: s.Kind, Location: s.Location, Ref: s.Ref, Commit: s.Commit, Path: s.Path, Digest: s.Digest}
		}
		q := e
		if e.JSON {
			q = quietOut(e)
		}
		plan, err := stage(ctx, q, req)
		if err != nil {
			return nil, err
		}
		c := plan.Consent
		if !c.OK {
			return nil, printed(e, (*Staged)(c))
		}
		return (*Staged)(withoutIconData(c)), nil
	})
}
