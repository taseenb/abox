package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// config sync's two sides (in process, or a box a client reaches) and the box's hidden halves a client calls.

// applyStep is config.write's apply (engine.ApplyLocked when nil); a test seam.
var applyStep func(ctx context.Context, b *apply.Box, source string) error

// local is the box in process; its apply's lines go where e's long lines go (a quiet command's details).
type local struct {
	e *cli.Env
}

func (l local) name() string { return "the box" }
func (l local) onBox() bool  { return true }

func (l local) do(ctx context.Context, op string, args any) (any, error) {
	p, err := l.e.BoxPaths(ctx, false)
	if err != nil {
		return nil, err
	}
	env := l.e.Env
	d := ops.CLIDeps(ctx, env.Session, p, l.e.Warnf)
	d.Env, d.Apply = &env, applyStep
	return ops.Do(ctx, d, ops.Must(op), args)
}

func (l local) state(ctx context.Context, files bool) (*ops.ConfigSyncState, error) {
	res, err := l.do(ctx, "config.state", ops.ConfigStateArgs{Files: files})
	if err != nil {
		return nil, err
	}
	return res.(*ops.ConfigSyncState), nil
}

func (l local) write(ctx context.Context, args ops.ConfigWriteArgs) (*ops.ConfigWritten, error) {
	res, err := l.do(ctx, "config.write", args)
	if w, ok := res.(*ops.ConfigWritten); ok && w != nil {
		return w, err
	}
	return nil, err
}

type far struct {
	e      *cli.Env
	client *remote.Client
	box    remote.Box
}

func (f far) name() string { return f.box.Name }
func (f far) onBox() bool  { return false }

func (f far) state(ctx context.Context, files bool) (*ops.ConfigSyncState, error) {
	args := []string{}
	if files {
		args = append(args, "--files")
	}
	st, err := opverb.BoxAnswer[ops.ConfigSyncState](ctx, f.e, f.client, remote.Request{From: f.e, Box: f.box, Verb: []string{"config", "state"}, Args: args, Root: true})
	if err != nil {
		return nil, err
	}
	// it names a folder of this machine's ~/.abox that the sync reads, sends and writes
	if st.AdminDir != "" {
		if err := ext.CheckAdminDir(st.AdminDir); err != nil {
			return nil, fmt.Errorf("the box names a folder that abox config sync does not keep, so nothing was synced: %w", err)
		}
	}
	return st, nil
}

func (f far) write(ctx context.Context, args ops.ConfigWriteArgs) (*ops.ConfigWritten, error) {
	body, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	return opverb.BoxAnswer[ops.ConfigWritten](ctx, f.e, f.client, remote.Request{From: f.e, Box: f.box, Verb: []string{"config", "write"}, Root: true,
		Stdin: bytes.NewReader(body), StdinApart: true})
}

func sideOf(e *cli.Env, client *remote.Client, verb string) (side, error) {
	if e.BoxName == "" {
		if err := e.Require(cli.NeedRoot, verb); err != nil {
			return nil, err
		}
		return local{e: e}, nil
	}
	if client == nil {
		return nil, errors.New("this build cannot reach boxes")
	}
	b, err := client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	return far{e: e, client: client, box: b}, nil
}

// where: ~/.abox: the admin's home on a box (sudo's HOME is root's), $HOME on a client.
type where struct {
	home  string
	admin sys.Admin
	// owned: files written here as root go to the admin
	owned bool
}

func whereOf(ctx context.Context, e *cli.Env) (where, error) {
	if e.BoxName != "" {
		home := e.Getenv("HOME")
		if home == "" {
			return where{}, errors.New("HOME is not set")
		}
		return where{home: home}, nil
	}
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return where{}, err
	}
	root := e.IsRoot != nil && e.IsRoot()
	a, err := sys.AdminOf(ctx, e.Session, p, root)
	if err != nil {
		return where{}, err
	}
	return where{home: a.Home, admin: a, owned: root && !testhooks.Test(e.Getenv) && a.User != "root"}, nil
}

func (w where) give(ctx context.Context, e *cli.Env, paths ...string) {
	if !w.owned {
		return
	}
	for _, p := range paths {
		if _, err := e.FS.Lstat(p); err != nil {
			continue
		}
		res, err := e.Runner.Run(ctx, sys.Cmd{Name: "chown", Args: []string{"-R", "--no-dereference", w.admin.User + ":", "--", p},
			Timeout: sys.TimeoutQuick})
		if err != nil || !res.OK() {
			e.Warnf("could not give %s to %s", p, w.admin.User)
		}
	}
}

// ---- the box's hidden halves, for a client

type stateRequest struct{ files bool }

type SyncState ops.ConfigSyncState

func (s *SyncState) Human(w io.Writer, _ *render.Renderer) {
	for _, k := range slices.Sorted(maps.Keys(s.Files)) {
		fmt.Fprintf(w, "%s %s\n", s.Files[k], k)
	}
}

func stateCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"config", "state"},
		Summary: "(called by a client's abox config sync) the deployed configuration's state",
		Where:   cli.OnBox,
		Needs:   cli.NeedRoot,
		Remote:  cli.RemotePassthrough,
		Hidden:  true,
	}, func(fs *flag.FlagSet, r *stateRequest) {
		fs.BoolVar(&r.files, "files", false, "the files' contents too")
	}, func(ctx context.Context, e *cli.Env, r *stateRequest, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("config state takes no arguments")
		}
		st, err := local{e: e}.state(ctx, r.files)
		if err != nil {
			return nil, err
		}
		return (*SyncState)(st), nil
	})
}

type Written ops.ConfigWritten

func (w *Written) Human(out io.Writer, _ *render.Renderer) {
	fmt.Fprintf(out, "wrote %s; removed %s; applied %v\n", strings.Join(w.Written, ","), strings.Join(w.Removed, ","), w.Applied)
}

const maxWrite = 64 << 20

func writeCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"config", "write"},
		Summary: "(called by a client's abox config sync) write the files on standard input, then apply",
		Where:   cli.OnBox,
		Needs:   cli.NeedRoot,
		Remote:  cli.RemotePassthrough,
		Hidden:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("config write takes no arguments. It reads the change from standard input")
		}
		data, err := io.ReadAll(io.LimitReader(e.In, maxWrite+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxWrite {
			return nil, fmt.Errorf("the change sent is larger than %d MiB", maxWrite>>20)
		}
		decoded, err := ops.Must("config.write").Decode(data)
		if err != nil {
			return nil, err
		}
		// the output is the answer the client decodes: the apply's lines are the details (on stderr: with -v, as they
		// come; else after a failure)
		q, done := e.Quiet()
		w, err := local{e: q}.write(ctx, decoded.(ops.ConfigWriteArgs))
		if err != nil {
			return nil, done(err)
		}
		return (*Written)(w), done(nil)
	})
}
