package history

import (
	"context"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
)

// clientLedger: the box's ledger as a client names it, under the admin's home there.
var clientLedger = box.LedgerFile(box.Paths{Home: "~"})

// clientRun: history from a client. The box's JSON is the bare array, so an empty answer of a filter comes back without
// the box's words; the client says the same line from its own flags.
func clientRun(_ context.Context, _ *cli.Env, _ string, args []string, send func([]string) (cli.Result, error)) (cli.Result, error) {
	res, err := send(args)
	if err != nil {
		return res, err
	}
	h, ok := res.(History)
	if !ok || len(h.Runs) != 0 {
		return res, nil
	}
	var r request
	r.Repo, r.Project = filterOf(args)
	if r.Repo != "" || r.Project != "" {
		h.empty = r.noRuns(clientLedger, false)
	}
	return h, nil
}

// filterOf: --repo and --project in args, as the flag package reads them (-name or --name, =VALUE or the next word),
// up to "--".
func filterOf(args []string) (repo, project string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name, value, eq := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if name != "repo" && name != "project" {
			continue
		}
		if !eq && i+1 < len(args) {
			i++
			value = args[i]
		}
		if name == "repo" {
			repo = value
		} else {
			project = value
		}
	}
	return repo, project
}
