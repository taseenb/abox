package ops

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/secret"
)

// A repository's values as operations: put and removed at once under the apply lock (repoflow's store), never through
// `config sync` or its plan. A value reaches the store as a secret.Secret decoded from the request, never a Go string,
// and no answer or audit line carries it.

// valuesTimeout covers the store's lock (a minute), the sealing and the secrets proxy's restart.
const valuesTimeout = 5 * time.Minute

func init() {
	register(
		&Op{Name: "secret.list", Root: true, Timeout: time.Minute, Decode: strict[ValuesListArgs], Run: typed(valuesList)},
		&Op{Name: "secret.put", Write: true, Root: true, Sensitive: true, Timeout: valuesTimeout, Decode: strict[ValuesPutArgs],
			Run: typed(valuesPut), AuditArgs: valuesAudit},
		&Op{Name: "secret.remove", Write: true, Root: true, Sensitive: true, Timeout: valuesTimeout, Decode: strict[ValuesRemoveArgs],
			Run: typed(valuesRemove), AuditArgs: valuesAudit},
	)
}

type ValuesListArgs struct {
	Repo string `json:"repo"`
}

type ValueRecord struct {
	Repo      string   `json:"repo"`
	Name      string   `json:"name"`
	Class     string   `json:"class"`
	Hosts     []string `json:"hosts,omitempty"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at"`
}

type ValuesList struct {
	Values []ValueRecord `json:"values"`
}

func valuesList(ctx context.Context, d Deps, args ValuesListArgs) (*ValuesList, error) {
	if args.Repo != "" && !box.ValidRepoSlug(args.Repo) {
		return nil, BadRequest("repo is OWNER/REPO")
	}
	s, err := repoflow.OpenValues(ctx, d.env())
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	recs, err := s.Records()
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	out := &ValuesList{Values: []ValueRecord{}}
	for _, r := range repoflow.SortedValues(recs) {
		if args.Repo != "" && !strings.EqualFold(r.Repo, args.Repo) {
			continue
		}
		out.Values = append(out.Values, ValueRecord{Repo: r.Repo, Name: r.Name, Class: r.Class, Hosts: r.Hosts,
			CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

type ValuesPutArgs struct {
	Repo   string     `json:"repo"`
	Values []PutValue `json:"values"`
}

type PutValue struct {
	Name  string   `json:"name"`
	Class string   `json:"class"`
	Value Secret   `json:"value"`
	Hosts []string `json:"hosts"`
}

const maxValues = 64

func valuesPut(ctx context.Context, d Deps, args ValuesPutArgs) (*repoflow.PutResult, error) {
	defer func() {
		for _, v := range args.Values {
			v.Value.Destroy()
		}
	}()
	if !box.ValidRepoSlug(args.Repo) {
		return nil, BadRequest("repo is OWNER/REPO")
	}
	if len(args.Values) == 0 || len(args.Values) > maxValues {
		return nil, BadRequest("values holds 1 to %d values", maxValues)
	}
	specs := make([]repoflow.Spec, len(args.Values))
	values := make([]secret.Secret, len(args.Values))
	for i, v := range args.Values {
		switch {
		case !v.Value.Given():
			return nil, BadRequest("%s has no value", repoflow.NameWord(v.Name))
		case v.Class == box.ClassPlain && len(v.Hosts) > 0:
			return nil, BadRequest("%s is a plain value, so it has no hosts", repoflow.NameWord(v.Name))
		case v.Class != box.ClassPlain && v.Class != box.ClassSecret:
			return nil, BadRequest("class is secret or plain")
		}
		specs[i] = repoflow.Spec{Name: v.Name, Class: v.Class, Hosts: v.Hosts}
		values[i] = v.Value.Secret
	}
	s, err := repoflow.OpenValues(ctx, d.env())
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	res, err := s.Put(ctx, args.Repo, specs, values)
	return res, valuesError(err)
}

func valuesError(err error) error {
	if err == nil {
		return nil
	}
	var refusal *repoflow.Refusal
	if errors.As(err, &refusal) {
		return &Error{Kind: KindRefused, Detail: strings.Join(refusal.Problems, "; ") + ". Nothing was changed", Err: err}
	}
	return repoError(err)
}

func valuesAudit(args any) map[string]any {
	switch a := args.(type) {
	case ValuesPutArgs:
		specs := make([]repoflow.Spec, len(a.Values))
		for i, v := range a.Values {
			specs[i] = repoflow.Spec{Name: v.Name, Class: v.Class}
		}
		return repoflow.PutAudit(a.Repo, specs)
	case ValuesRemoveArgs:
		return repoflow.RemoveAudit(a.Repo, []string{a.Name})
	}
	return nil
}

type ValuesRemoveArgs struct {
	Repo string `json:"repo"`
	Name string `json:"name"`
}

func valuesRemove(ctx context.Context, d Deps, args ValuesRemoveArgs) (*repoflow.RemoveResult, error) {
	if !box.ValidRepoSlug(args.Repo) {
		return nil, BadRequest("repo is OWNER/REPO")
	}
	if box.RepoValueNameProblem(args.Name) != "" {
		return nil, BadRequest("name is a value's name")
	}
	s, err := repoflow.OpenValues(ctx, d.env())
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	res, err := s.Remove(ctx, args.Repo, []string{args.Name})
	return res, valuesError(err)
}
