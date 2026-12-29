// Package sessioncmd: `abox session open`, the box verb behind `abox WORD [UNIT] [FLAGS]` (WORD a release harness's
// alias). The client turns the alias into this verb (cli.SessionPath); its git identity and the harness's prefs (the
// session block's) go apart, on standard input, only when they changed (ClientRun, session.prefs); the box opens the
// session in one sudo.
package sessioncmd

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
)

// OpenRequest: a session to open. Unit "" asks the picker. Args go to the harness as they are, in order.
type OpenRequest struct {
	Unit    string
	Harness string
	Args    []string
}

// Open: the session's handler (opener.go's open; a test seam).
var Open func(ctx context.Context, e *cli.Env, r OpenRequest) error

func Register(reg *cli.Registry, client *remote.Client) {
	reg.Add(openCommand(client))
	reg.Add(idleCommand())
}

func openCommand(client *remote.Client) *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    cli.SessionPath,
		Args:    "[OWNER/REPO|PROJECT] --harness ID [-- ARGS...]",
		Summary: "open a person's session on the box (abox WORD [OWNER/REPO|PROJECT] [FLAGS], WORD a harness's alias)",
		Where:   cli.OnBox,
		Needs:   cli.NeedRoot | cli.NeedInstalled | cli.NeedTty,
		Remote:  cli.RemoteInteractive,
		RawArgs: true,
		NoJSON:  true,
		Hidden:  true,
		TerminalOnly: "The harness shows its own screen on a terminal. " +
			"Run it from a terminal, without ABOX_NON_INTERACTIVE=1",
		ClientRun: clientRun(client),
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		r, err := ParseOpen(args)
		if err != nil {
			return nil, err
		}
		return nil, Run(ctx, e, r)
	})
}

// Run: the session r.
func Run(ctx context.Context, e *cli.Env, r OpenRequest) error {
	return Open(ctx, e, r)
}

// ParseOpen: [UNIT] --harness ID [-- ARGS...]. The option comes before --; every word after -- is the harness's.
func ParseOpen(args []string) (OpenRequest, error) {
	var r OpenRequest
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			r.Args = slices.Clone(args[i+1:])
			break
		}
		if !strings.HasPrefix(a, "-") {
			if r.Unit != "" {
				return OpenRequest{}, flow.Usagef("abox session open takes one repository or project, got %s and %s", r.Unit, a)
			}
			r.Unit = a
			continue
		}
		name, value, has := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if name != "harness" {
			// the name only: a mistyped word may carry a value that is no one's business
			word, _, _ := strings.Cut(a, "=")
			return OpenRequest{}, flow.Usagef("abox session open has no option %s. Put the harness's own flags after --", word)
		}
		if !has {
			if i+1 >= len(args) {
				return OpenRequest{}, flow.Usagef("--%s needs a value", name)
			}
			i++
			value = args[i]
		}
		if err := r.set(name, value); err != nil {
			return OpenRequest{}, err
		}
	}
	if r.Harness == "" {
		return OpenRequest{}, flow.Usagef("abox session open needs --harness ID")
	}
	return r, nil
}

func (r *OpenRequest) set(name, value string) error {
	if name == "harness" {
		r.Harness = value
	}
	return nil
}

// plain: a value fit for one git config line (no newline or other control character).
func plain(s string) bool {
	return !strings.ContainsFunc(s, unicode.IsControl)
}
