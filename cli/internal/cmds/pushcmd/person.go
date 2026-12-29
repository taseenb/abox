package pushcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/gateway"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The person's own `abox push`, inside a session: run by the person's account on the box, without sudo.

// uidOf is the process's real uid (a test's stands in).
var uidOf = os.Getuid

// getwd is the process's working directory (a test's stands in): $PWD only when it names the same directory, as shells
// do. A program started without a shell (make -C, a tool's spawn with its own cwd, a git hook) may pass down a stale
// $PWD, which must never name the unit pushed.
var getwd = os.Getwd

// isPerson refuses every account but the person's (the agents' included): root's path is onBox. The account is the
// process's real uid, never $USER (which the caller sets); the person's uid is the instance's record, else the lookup.
func isPerson(ctx context.Context, e *cli.Env) (box.DevAccount, error) {
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return box.DevAccount{}, err
	}
	in, err := box.LoadInstance(e.FS, p.Instance)
	if err != nil {
		in = nil
	}
	dev := box.DevAccountRecorded(in, p, e.Getenv, func(name string) (box.Account, bool) { return sys.LookupAccount(ctx, e.Runner, name) })
	if dev.UID == "" || dev.UID != strconv.Itoa(uidOf()) {
		return box.DevAccount{}, fmt.Errorf("only root and the person's account %s may run abox push", dev.User)
	}
	return dev, nil
}

// noteAccount: the person's account and environment the picker's notes read the session folders with (as the session
// picker's facts: the instance's record, else the default; ext.DevEnviron's environment).
func noteAccount(ctx context.Context, e *cli.Env, p box.Paths) cli.NoteAccount {
	in, err := box.LoadInstance(e.FS, p.Instance)
	if err != nil {
		in = nil
	}
	a := cli.NoteAccount{Dev: box.DevAccountRecorded(in, p, e.Getenv, func(name string) (box.Account, bool) { return sys.LookupAccount(ctx, e.Runner, name) })}
	if in != nil {
		if state, err := ext.StateOf(in); err == nil {
			a.Environ = ext.DevEnviron(state, a.Dev, p.Tree)
		}
	}
	return a
}

// inSession pushes as the person's account: the secret from its own ~/.git-credentials, the unit from the folder.
func inSession(ctx context.Context, e *cli.Env, dev box.DevAccount, a ops.SessionPushArgs) (*ops.SessionPushed, error) {
	user, home := dev.User, dev.Home
	if home == "" {
		home = e.Getenv("HOME")
	}
	data, err := e.FS.ReadFile(filepath.Join(home, box.GatewayCredentialsFile))
	if err != nil {
		return nil, errors.New("the person's account has no gateway secret. From your computer, run abox upgrade to make it again")
	}
	secret, ok := box.GatewaySecretIn(data, user)
	if !ok {
		return nil, errors.New("the person's " + box.GatewayCredentialsFile + " holds no gateway secret. From your computer, run abox upgrade to make it again")
	}
	dir, err := getwd()
	if err != nil {
		return nil, fmt.Errorf("could not read the working directory: %w", err)
	}
	op := ops.Must("session.push")
	ctx, cancel := context.WithTimeout(ctx, op.Timeout)
	defer cancel()
	gw := gateway.BoxCaller(user, secret)
	return ops.PushAsPerson(ctx, ops.PersonPush{FS: e.FS, Runner: e.Runner, Work: filepath.Join(home, "work"), Dir: dir, Now: e.Now,
		Access: func(ctx context.Context, slug string, change bool) (sys.RepoAccess, error) {
			a, err := gw.Access(ctx, slug, change)
			return sys.RepoAccess(a), err
		},
		Draft: func(ctx context.Context, slug, head, title, body string) (string, bool, error) {
			a, err := gw.Draft(ctx, gateway.DraftRequest{Slug: slug, Head: head, Title: title, Body: body})
			return a.URL, a.Existing, err
		}}, a)
}
