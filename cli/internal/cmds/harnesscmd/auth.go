package harnesscmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The harness's sign-in: `abox harness login|logout [ID]` and the hidden `abox harness signin-status [ID]` (the status
// of `abox WORD status`, the alias; `abox harness status` is the overview) run the harness's manifest auth argvs (the
// default's without ID, else the installed harness ID names) on the user's terminal, through ops.HarnessAuth (as the
// agents, in a session of their own, a clean environment; status masked; login refused while the subscription
// provider's key is sealed). A harness without auth names `sudo abox provider login ID`.

var AuthVerbs = []string{"login", "logout", "status"}

var authSummaries = map[string]string{
	"login":  "sign the harness in with its own account",
	"logout": "sign the harness out",
	"status": "show whether the harness is signed in",
}

var authExamples = map[string][]string{
	"login":  {"abox -b prod harness login"},
	"logout": {"sudo abox harness logout"},
}

// authLong: login's text holds the rules; logout and status need none.
var authLong = map[string]string{
	"login": "abox reads only the sign-in's end date from the credentials, and shows no token. The sign-in is refused " +
		"while the provider's key is sealed. A harness with no sign-in uses keys from sudo abox provider login.",
}

// SigninStatus: the registered word of the sign-in's status (the alias's status verb).
const SigninStatus = "signin-status"

func authCommand(verb string) *cli.Command {
	word := verb
	if verb == "status" {
		word = SigninStatus
	}
	spec := cli.Spec{
		Path:     []string{"harness", word},
		Hidden:   word == SigninStatus, // abox WORD status shows it
		Args:     "[ID]",
		Summary:  authSummaries[verb],
		Long:     authLong[verb],
		Examples: authExamples[verb],
		Where:    cli.OnBox,
		Needs:    cli.NeedRoot | cli.NeedInstalled,
		Remote:   cli.RemoteInteractive,
		NoJSON:   true,
	}
	if verb != "status" {
		spec.TerminalOnly = "The harness's sign-in asks its questions on a terminal. Run it from a terminal, without --json or ABOX_NON_INTERACTIVE=1"
	}
	return cli.Simple(spec, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("harness %s takes one harness id: %s", word, strings.Join(box.HarnessIDs(), ", "))
		}
		word := ""
		if len(args) == 1 {
			word = args[0]
		}
		return nil, runAuth(ctx, e, verb, word)
	})
}

// runAuth: verb on the harness word names (an id or its alias; "" the default).
func runAuth(ctx context.Context, e *cli.Env, verb, word string) error {
	p, err := e.BoxPaths(ctx, true)
	if err != nil {
		return err
	}
	ab := apply.New(ctx, e.Session, p, true)
	m, err := authHarness(e.Session.FS, p, word)
	if err != nil {
		return err
	}
	return Auth{Runner: e.Runner, Stat: e.Session.FS.Stat, Agents: ab.Agents(), Tree: p.Tree, Getenv: e.Getenv,
		Sealed: ab.Store.Has}.Run(ctx, m, verb, e.In, e.Out, e.Err)
}

// authHarness: the manifest of the harness word names, which the box must hold; the default's when word is "".
func authHarness(files sys.FS, p box.Paths, word string) (*ext.Manifest, error) {
	if word == "" {
		if m := apply.ActiveHarnessManifest(files, p); m != nil {
			return m, nil
		}
		cat, _ := apply.Catalog(files, p.Tree, p)
		return nil, errors.New(ext.NoHarness(cat, ""))
	}
	id, known := box.HarnessWord(word)
	if !known {
		return nil, flow.Usagef("%s is not a harness. The harnesses: %s", word, strings.Join(box.HarnessIDs(), ", "))
	}
	if m := apply.HarnessManifest(files, p, id); m != nil && slices.Contains(apply.HarnessesAt(files, p), id) {
		return m, nil
	}
	return nil, fmt.Errorf("%s is not installed on this box. Run sudo abox ext add %s to add it", id, id)
}

// Auth runs a harness's auth argvs (ops.HarnessAuth: harness.signin runs its status too).
type Auth = ops.HarnessAuth
