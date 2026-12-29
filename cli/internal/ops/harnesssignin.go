package ops

import (
	"context"
	"slices"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
)

// harness.signin: an installed harness's own sign-in, as `abox WORD status` says it (HarnessAuth.Signin): its manifest's
// auth.status run as the agents with no terminal, its answer masked. A harness's page asks it to show the sign-in and to
// check it again; nothing polls it, and the overview (harness.status) runs no harness program. Only that harness's own
// page may ask it (OwnHarness), beside abox's own web UI.

func init() {
	register(&Op{Name: "harness.signin", Root: true, Timeout: time.Minute, OwnHarness: true, Decode: strict[HarnessSigninArgs],
		Run: typed(harnessSignin)})
}

// HarnessSigninArgs: the harness, by its id.
type HarnessSigninArgs struct {
	ID string `json:"id"`
}

func harnessSignin(ctx context.Context, d Deps, a HarnessSigninArgs) (*HarnessSignin, error) {
	if !box.IsHarness(a.ID) {
		return nil, Refused("%q is not a harness id", a.ID)
	}
	e := d.env()
	m := apply.HarnessManifest(e.Session.FS, d.P, a.ID)
	if m == nil || !slices.Contains(apply.HarnessesAt(e.Session.FS, d.P), a.ID) {
		return nil, NotInstalled(a.ID)
	}
	ab := apply.New(ctx, e.Session, d.P, true)
	return HarnessAuth{Runner: e.Session.Runner, Stat: e.Session.FS.Stat, Agents: ab.Agents(), Tree: d.P.Tree, Getenv: e.Session.Getenv,
		Sealed: ab.Store.Has}.Signin(ctx, m)
}
