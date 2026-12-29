package repos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/secret"
)

type side interface {
	candidates(ctx context.Context) (*Candidates, error)
	inspect(ctx context.Context, slug string) (*Inspected, error)
	// add writes slug's entry; note: why the repo host was not asked about it ("" when it was, or on a client)
	add(ctx context.Context, slug string, r *addRequest) (note string, err error)
	put(ctx context.Context, slug string, specs []repoflow.Spec, values []secret.Secret) error
	apply(ctx context.Context) error
	// preview: the repo host asked about slug before the question (its line and note said); on a client nothing, the
	// box's plan step asks it
	preview(ctx context.Context, slug string, r *addRequest) error
	// do runs one of the box's planned operations (opverb.DoFunc): here, or on the box through `abox admin op NAME`
	do(ctx context.Context, e *cli.Env, name string, args any) (any, error)
}

// sideFor: the box a `repos add` that changes more than the entry drives (what: the verb, for a refusal).
func sideFor(e *cli.Env, client *remote.Client, what string) (side, error) {
	if e.BoxName == "" {
		if err := e.Require(cli.NeedRoot|cli.NeedInstalled, what); err != nil {
			return nil, err
		}
		return local{e}, nil
	}
	if client == nil {
		return nil, errors.New("this build cannot reach boxes")
	}
	b, err := client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	return remoteSide{e: e, client: client, box: b}, nil
}

type local struct{ e *cli.Env }

func (l local) candidates(ctx context.Context) (*Candidates, error) {
	return repoflow.CandidatesOf(ctx, &l.e.Env)
}

func (l local) inspect(ctx context.Context, slug string) (*Inspected, error) {
	return repoflow.InspectOf(ctx, &l.e.Env, slug)
}

// logged: l's Env with its output in the details and no steps of its own (it runs inside one).
func (l local) logged() *cli.Env {
	c := l.e.Logged()
	c.Progress = nil
	return c
}

func (l local) add(ctx context.Context, slug string, r *addRequest) (string, error) {
	res, err := repoflow.AddRepo(ctx, &l.logged().Env, slug, r.request())
	if err != nil {
		return "", err
	}
	return res.Note(), nil
}

// put sets slug's values on the way to the apply that adds it (Values.Adding: no warning that it is not one yet).
func (l local) put(ctx context.Context, slug string, specs []repoflow.Spec, values []secret.Secret) error {
	s, err := repoflow.OpenValues(ctx, &l.logged().Env)
	if err != nil {
		return err
	}
	s.Adding = true
	_, err = s.Put(ctx, slug, specs, values)
	return err
}

func (l local) apply(ctx context.Context) error {
	_, err := adminfiles.ApplyEdit(ctx, &l.logged().Env, false, "")
	return err
}

func (l local) preview(ctx context.Context, slug string, r *addRequest) error {
	added, err := repoflow.PreviewAddRepo(ctx, &l.e.Env, slug, r.request())
	if err == nil && added.Note() != "" {
		warn(l.e, added.Note())
	}
	return err
}

func (l local) do(ctx context.Context, e *cli.Env, name string, args any) (any, error) {
	return opverb.Do(ctx, e, name, args)
}

type remoteSide struct {
	e      *cli.Env
	client *remote.Client
	box    remote.Box
}

func (r remoteSide) decode(ctx context.Context, verb, args []string, into any) error {
	out, err := r.client.Exec(ctx, r.e.Session, remote.Request{From: r.e, Box: r.box, Verb: verb, Args: args, Mode: remote.ModeDecode, Root: true})
	if err != nil {
		return err
	}
	if err := json.Unmarshal(out.Stdout, into); err != nil {
		return fmt.Errorf("the box's answer to %s does not parse", strings.Join(verb, " "))
	}
	return nil
}

func (r remoteSide) candidates(ctx context.Context) (*Candidates, error) {
	var c Candidates
	return &c, r.decode(ctx, []string{"repos", "candidates"}, nil, &c)
}

func (r remoteSide) inspect(ctx context.Context, slug string) (*Inspected, error) {
	var in Inspected
	return &in, r.decode(ctx, []string{"repos", "inspect"}, []string{slug}, &in)
}

// logged runs verb on the box, its output in the details.
func (r remoteSide) logged(ctx context.Context, verb, args []string) error {
	_, err := r.client.Exec(ctx, r.e.Logged().Session, remote.Request{From: r.e, Box: r.box, Verb: verb, Args: args, Mode: remote.ModePassthrough, Root: true})
	return err
}

func (r remoteSide) add(ctx context.Context, slug string, req *addRequest) (string, error) {
	return "", r.logged(ctx, []string{"repos", "add"}, append(req.args(slug), "--edit-only"))
}

// put sends slug's values to the box's secret put as a repository being added (repoflow.AddingFlag).
func (r remoteSide) put(ctx context.Context, slug string, specs []repoflow.Spec, values []secret.Secret) error {
	send, err := repoflow.Remote(&r.e.Logged().Env, r.e, r.client, true)
	if err != nil {
		return err
	}
	return send(ctx, slug, specs, values)
}

func (r remoteSide) apply(ctx context.Context) error {
	return r.logged(ctx, []string{"config", "sync"}, []string{"--yes"})
}

func (r remoteSide) preview(context.Context, string, *addRequest) error { return nil }

// do runs the box's operation name as root (`abox admin op NAME`, its arguments on standard input); a refusal comes
// back as the operation's error, its hints in this machine's form.
func (r remoteSide) do(ctx context.Context, e *cli.Env, name string, args any) (any, error) {
	answer, err := opverb.BoxOp(ctx, e, r.client, r.box, []string{name}, args)
	var refused *ops.Error
	if errors.As(err, &refused) {
		hinted := func(s string) string { return strings.ReplaceAll(s, "sudo abox ", r.e.BoxHint(r.e.BoxName)) }
		return nil, &ops.Error{Kind: refused.Kind, Detail: hinted(refused.Detail), Hint: hinted(refused.Hint)}
	}
	if err != nil {
		return nil, err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(answer, &keys); err != nil {
		return nil, fmt.Errorf("the box's answer to %s does not parse", name)
	}
	var res any = &ops.Planned{}
	if _, ok := keys["applied"]; ok {
		res = &ops.ConfigApplied{}
	}
	if err := json.Unmarshal(answer, res); err != nil {
		return nil, fmt.Errorf("the box's answer to %s does not parse", name)
	}
	return res, nil
}
