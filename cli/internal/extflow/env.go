package extflow

import (
	"context"
	"fmt"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Env is what the extension flows touch of the box: the session, its paths (agents' account looked up), whether the
// caller is root (the outside catalog and agents' user units are root's), and the actor (a staged tree's added_by). A
// face builds it (NewEnv); extflow never prints, asks or exits.
type Env struct {
	S     sys.Session
	P     box.Paths
	Root  bool
	Actor string
}

// NewEnv: the actor is the sudo user, else the user, else root.
func NewEnv(ctx context.Context, s sys.Session, root bool) (Env, error) {
	p, err := box.PathsFromEnv(s.Getenv, func(name string) (box.Account, bool) { return sys.LookupAccount(ctx, s.Runner, name) })
	if err != nil {
		return Env{}, err
	}
	actor := "root"
	for _, name := range []string{"SUDO_USER", "USER"} {
		if u := s.Getenv(name); u != "" && render.Line(u) == u {
			actor = u
			break
		}
	}
	return Env{S: s, P: p, Root: root, Actor: actor}, nil
}

func (e Env) now() time.Time {
	if e.S.Now != nil {
		return e.S.Now()
	}
	return time.Now()
}

func (e Env) admin(ctx context.Context) (sys.Admin, error) { return sys.AdminOf(ctx, e.S, e.P, e.Root) }

// UsageError: a request extflow cannot take as asked: the CLI exits 2, an operation answers a bad request.
type UsageError struct{ Msg string }

func (u *UsageError) Error() string { return u.Msg }

func usagef(format string, args ...any) error { return &UsageError{Msg: fmt.Sprintf(format, args...)} }

// RootEquivalentError: a root-equivalent outside tree was applied without its gate: the faces say how to give it.
type RootEquivalentError struct{ ID string }

func (r *RootEquivalentError) Error() string {
	return r.ID + " is root-equivalent, so its apply needs allow_root_equivalent. Its consent shows why"
}
