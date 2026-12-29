//go:build aboxtesthooks

// Package testhooks holds the hidden `abox internal ...` verbs the shell suites call, registered only in the test build
// (tag aboxtesthooks): a release has no `internal` command. The list is exact: a verb or operation no suite calls is
// deleted.
package testhooks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/hostpkg"
	"github.com/taseenb/abox/cli/internal/life"
	"github.com/taseenb/abox/cli/internal/sys"
	hooks "github.com/taseenb/abox/cli/internal/testhooks"
)

func Commands() []*cli.Command {
	return append([]*cli.Command{internalPaths(), internalSandbox(), internalInstall(), internalInstance(), internalApply(),
		internalProviders(), internalDevAccount(), internalPersonSandbox(), internalHarnessSandbox(), internalHelperSandbox(), internalUserWall(), internalAsAgentsWalled(), internalExtData()}, credCommands()...)
}

// internalInstall: the installer's steps one by one, for the suites that stage a tree in a sandbox.
func internalInstall() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", "install"},
		Args:    "OP [ARGS...]",
		Summary: "the installer's steps for the test suites",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, notAnAnswer(err)
		}
		switch {
		case len(args) >= 2 && args[0] == "packages":
			return packages(ctx, e, p, args[1], args[2:])
		case len(args) == 2 && args[0] == "runtime":
			return runtime(ctx, e, p, args[1])
		case len(args) == 2 && args[0] == "services":
			return services(ctx, e, p, args[1])
		}
		return nil, flow.Usagef("internal install: unknown operation or arguments: %v", args)
	})
}

// internalInstance writes the instance manifest's first lines: init and add-secret.
func internalInstance() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", "instance"},
		Args:    "init ACCOUNT HOME | add-secret NAME FILE HOW",
		Summary: "the instance manifest's writers for the test suites",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) == 0 || (args[0] != "init" && args[0] != "add-secret") {
			return nil, flow.Usagef("internal instance: unknown operation or arguments: %v", args)
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, notAnAnswer(err)
		}
		w := &sys.InstanceFile{FS: e.FS, Path: p.Instance, Owners: !hooks.Test(e.Getenv)}
		at := e.Now().UTC().Format("2006-01-02T15:04:05Z")
		switch {
		case args[0] == "init" && len(args) == 3:
			err = w.Init(args[1], args[2], at, sys.RandomUUID)
		case args[0] == "add-secret" && (len(args) == 3 || len(args) == 4):
			how := box.ProvenanceCreated
			if len(args) == 4 && args[3] != "" {
				how = args[3]
			}
			err = w.Edit(func(in *box.Instance) error { in.AddSecret(args[1], args[2], how); return nil })
		default:
			return nil, flow.Usagef("internal instance: unknown operation or arguments: %s %v", args[0], args[1:])
		}
		if err != nil {
			return nil, notAnAnswer(err)
		}
		return nil, nil
	})
}

// step: a context INT, TERM and HUP never cancel (apt, dpkg and npm are never killed half way). SIGPIPE is handled
// until done: a vanished pipe (a suite's tee) fails a write instead of killing the step.
type step struct {
	ctx    context.Context
	s      sys.Session
	box    *apply.Box
	signal context.Context
	done   func()
}

func newStep(ctx context.Context, e *cli.Env, p box.Paths) *step {
	pipe := make(chan os.Signal, 1)
	signal.Notify(pipe, syscall.SIGPIPE)
	st := &step{ctx: context.WithoutCancel(ctx), s: e.Session, signal: ctx, done: func() { signal.Stop(pipe) }}
	st.s.Runner = sys.StopAfter{Runner: e.Runner, Stop: ctx}
	st.s.HTTP = st.s.StopHTTPAfter(ctx)
	st.box = apply.New(st.ctx, st.s, p, e.IsRoot != nil && e.IsRoot())
	return st
}

func (st *step) end(err error) error {
	st.done()
	switch {
	case st.signal.Err() != nil, errors.Is(err, sys.ErrInterrupted):
		return flow.Exit(130)
	case errors.Is(err, apply.ErrSaid):
		return flow.Exit(1)
	}
	return notAnAnswer(err)
}

func packages(ctx context.Context, e *cli.Env, p box.Paths, op string, args []string) (cli.Result, error) {
	test := hooks.Test(e.Getenv)
	st := newStep(ctx, e, p)
	k := &hostpkg.Packages{Ctx: st.ctx, S: st.s, P: p, Box: st.box, Inst: &sys.InstanceFile{FS: st.s.FS, Path: p.Instance, Owners: !test}, Test: test}
	switch {
	case op == "ensure":
		ok, err := k.Ensure(args...)
		if err != nil || ctx.Err() != nil {
			return nil, st.end(err)
		}
		st.done()
		if !ok {
			return nil, flow.Exit(1)
		}
		return nil, nil
	case op == "npm" && len(args) == 4:
		// a pinned npm tarball: NAME VERSION INTEGRITY TO (the test build's shim)
		_, err := k.Npm(hostpkg.NpmPin{Name: args[0], Version: args[1], Integrity: args[2], To: args[3]})
		return nil, st.end(err)
	}
	st.done()
	return nil, flow.Usagef("internal install: unknown operation or arguments: packages %s %v", op, args)
}

func source(e *cli.Env, p box.Paths) string {
	if src := e.Getenv("ABOX_SRC"); src != "" {
		return src
	}
	return p.Tree
}

func runtime(ctx context.Context, e *cli.Env, p box.Paths, op string) (cli.Result, error) {
	test := hooks.Test(e.Getenv)
	exe := ""
	if e.Executable != nil {
		exe, _ = e.Executable()
	}
	st := newStep(ctx, e, p)
	r := &life.Runtime{Ctx: st.ctx, S: st.s, P: p, Box: st.box, Inst: &sys.InstanceFile{FS: st.s.FS, Path: p.Instance, Owners: !test}, Test: test,
		Src: source(e, p), Exe: exe, Version: buildinfo.Version}
	steps := map[string]func() error{"node": r.Node, "runner": r.Runner, "tools": r.Tools, "web": r.Web, "config": r.Config,
		"smoke": r.Smoke}
	step, ok := steps[op]
	if !ok {
		st.done()
		return nil, flow.Usagef("internal install: unknown operation: runtime %s", op)
	}
	return nil, st.end(step())
}

func services(ctx context.Context, e *cli.Env, p box.Paths, op string) (cli.Result, error) {
	test := hooks.Test(e.Getenv)
	st := newStep(ctx, e, p)
	v := &life.Services{Ctx: st.ctx, S: st.s, P: p, Box: st.box, Inst: &sys.InstanceFile{FS: st.s.FS, Path: p.Instance, Owners: !test}, Test: test,
		Src: source(e, p), Stop: st.signal}
	steps := map[string]func() error{"agentd": v.Agentd, "web": v.Web}
	step, ok := steps[op]
	if !ok {
		st.done()
		return nil, flow.Usagef("internal install: unknown operation: services %s", op)
	}
	return nil, st.end(step())
}

func internalPaths() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", "paths"},
		Summary: "the box's paths as shell assignments",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("internal paths takes no arguments")
		}
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, notAnAnswer(err)
		}
		fmt.Fprint(e.Out, p.Assignments())
		return nil, nil
	})
}
