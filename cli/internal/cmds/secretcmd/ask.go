package secretcmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/ui"
)

// A verb missing its repository or name asks for it on a terminal (cli.Need): set and import on the terminal they run
// on (a client's: they run there and read the box's list over SSH), remove on the box's end of `ssh -t`. Without a
// terminal each keeps its usage error.

// readList is this box's values (repo's only, when not ""), and its repositories.
func readList(ctx context.Context, e *cli.Env, repo string) (*List, error) {
	s, err := repoflow.OpenValues(ctx, &e.Env)
	if err != nil {
		return nil, err
	}
	recs, err := s.Records()
	if err != nil {
		return nil, err
	}
	out := &List{Values: []Value{}, Repos: configured(ctx, e)}
	for _, r := range repoflow.SortedValues(recs) {
		if repo != "" && !strings.EqualFold(r.Repo, repo) {
			continue
		}
		out.Values = append(out.Values, Value{Repo: r.Repo, Name: r.Name, Class: r.Class, Hosts: r.Hosts, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

// configured: the box's repositories, its deployed configuration's and the admin's, each once (as the box spells it).
func configured(ctx context.Context, e *cli.Env) []string {
	out := []string{}
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return out
	}
	slugs := apply.ReadConfig(e.FS, p.ConfigDeployed).RepoSlugs()
	if a, err := e.Admin(ctx, p); err == nil {
		slugs = append(slugs, apply.ReadConfig(e.FS, a.File).RepoSlugs()...)
	}
	for _, s := range slugs {
		if !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, s) }) {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out
}

// listOf is the box's list: this box's, or from a client the box's `abox secret list --json`.
func listOf(ctx context.Context, e *cli.Env, client *remote.Client) (*List, error) {
	if e.BoxName == "" {
		return readList(ctx, e, "")
	}
	if client == nil {
		return nil, errors.New("this build cannot reach boxes")
	}
	b, err := client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	return opverb.BoxAnswer[List](ctx, e, client, remote.Request{From: e, Box: b, Verb: []string{"secret", "list"}})
}

// repoItems: the repositories to choose from, each with how many values it holds: the configured ones and those
// holding values (held: only those holding values).
func repoItems(l *List, held bool) []ui.Item {
	count := map[string]int{}
	for _, v := range l.Values {
		count[strings.ToLower(v.Repo)]++
	}
	var items []ui.Item
	add := func(slug, note string) {
		if slices.ContainsFunc(items, func(i ui.Item) bool { return strings.EqualFold(i.Name, slug) }) {
			return
		}
		n := count[strings.ToLower(slug)]
		if held && n == 0 {
			return
		}
		words := []string{values(n)}
		if note != "" {
			words = append(words, note)
		}
		items = append(items, ui.Item{Name: slug, Note: strings.Join(words, " · ")})
	}
	for _, r := range l.Repos {
		add(r, "")
	}
	for _, v := range l.Values {
		add(v.Repo, "not in the configuration")
	}
	return items
}

func values(n int) string {
	switch n {
	case 0:
		return "no value"
	case 1:
		return "1 value"
	}
	return fmt.Sprintf("%d values", n)
}

// valueItems: slug's values to choose from, each with its class and a secret's hosts.
func valueItems(l *List, slug string) []ui.Item {
	var items []ui.Item
	for _, v := range l.Values {
		if !strings.EqualFold(v.Repo, slug) {
			continue
		}
		note := "plain"
		if v.Class == box.ClassSecret {
			note = "secret · sent to " + strings.Join(v.Hosts, ", ")
		}
		items = append(items, ui.Item{Name: v.Name, Note: render.Line(note)})
	}
	return items
}
