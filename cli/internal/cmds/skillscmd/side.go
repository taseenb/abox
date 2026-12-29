package skillscmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/skills"
)

// side is the box: this machine (root, in process) or one a client reaches (the hidden verbs over SSH).
type side interface {
	state(ctx context.Context, files bool) (*ops.SkillsState, error)
	write(ctx context.Context, args ops.SkillsWriteArgs) (*ops.SkillsWritten, error)
	name() string
}

type local struct {
	e *cli.Env
}

func (l local) name() string { return "local" }

func (l local) do(ctx context.Context, op string, args any) (any, error) {
	p, err := l.e.BoxPaths(ctx, false)
	if err != nil {
		return nil, err
	}
	d := ops.CLIDeps(ctx, l.e.Session, p, l.e.Warnf)
	d.Env = &l.e.Env
	return ops.Do(ctx, d, ops.Must(op), args)
}

func (l local) state(ctx context.Context, files bool) (*ops.SkillsState, error) {
	res, err := l.do(ctx, "skills.state", ops.SkillsStateArgs{Files: files})
	if err != nil {
		return nil, err
	}
	return res.(*ops.SkillsState), nil
}

func (l local) write(ctx context.Context, args ops.SkillsWriteArgs) (*ops.SkillsWritten, error) {
	res, err := l.do(ctx, "skills.write", args)
	if w, ok := res.(*ops.SkillsWritten); ok && w != nil {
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

func (f far) state(ctx context.Context, files bool) (*ops.SkillsState, error) {
	args := []string{}
	if files {
		args = append(args, "--files")
	}
	st, err := opverb.BoxAnswer[ops.SkillsState](ctx, f.e, f.client, remote.Request{From: f.e, Box: f.box, Verb: []string{"skills", "state"}, Args: args, Root: true})
	if err != nil {
		return nil, err
	}
	// the names become paths on this machine, so the box gives none that leads out of the skills folder
	for _, r := range st.Skills {
		err := skills.CheckNames(r.Name, maps.Keys(r.Files))
		if err == nil {
			err = skills.CheckNames(r.Name, maps.Keys(r.Content))
		}
		if err != nil {
			return nil, fmt.Errorf("the box's list of skills is refused, and nothing was changed: %w", err)
		}
	}
	return st, nil
}

func (f far) write(ctx context.Context, args ops.SkillsWriteArgs) (*ops.SkillsWritten, error) {
	body, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	return opverb.BoxAnswer[ops.SkillsWritten](ctx, f.e, f.client, remote.Request{From: f.e, Box: f.box, Verb: []string{"skills", "write"}, Root: true,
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
