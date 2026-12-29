package repoflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The wizard reads the repo host through repo-host@1's socket, as root: the host's own credential, never the chassis's.

// repoHost: the repo host's client, or ErrNoRepoHost's words when there is none.
func repoHost(e *flow.Env, p box.Paths) (*sys.RepoHost, error) { return apply.RepoHostOf(e.FS, p) }

// hostError: a repo host's error as the wizard says it: its hint, else its cause.
func hostError(err error) error { return errors.New(sys.RepoHostWords(err)) }

type Candidates struct {
	Repos     []box.Candidate `json:"repos"`
	Truncated bool            `json:"truncated"`
	Notes     []string        `json:"notes,omitempty"`
}

func (c *Candidates) Human(w io.Writer, _ *render.Renderer) {
	for _, n := range c.Notes {
		fmt.Fprintf(w, "note: %s\n", n)
	}
	for _, r := range c.Repos {
		note := ""
		if r.Managed {
			note = "  (on this box)"
		}
		fmt.Fprintf(w, "%s  %s  %s%s\n", r.Slug, r.Base, VisibilityWord(r.Private), note)
	}
	if c.Truncated {
		fmt.Fprintln(w, "(only the first 500)")
	}
}

func VisibilityWord(private bool) string {
	if private {
		return "private"
	}
	return "public"
}

// CandidatesOf: the host's repositories by slug (case-insensitive, first kept), marked when configured.
func CandidatesOf(ctx context.Context, e *flow.Env) (*Candidates, error) {
	p, a, err := Start(ctx, e, "no admin configuration at FILE. Run the installer first")
	if err != nil {
		return nil, err
	}
	h, err := repoHost(e, p)
	if err != nil {
		return nil, err
	}
	list, err := h.Repos(ctx)
	if err != nil {
		return nil, hostError(err)
	}
	res := &Candidates{Repos: []box.Candidate{}, Truncated: list.Truncated}
	seen := map[string]bool{}
	for _, r := range list.Repos {
		key := strings.ToLower(r.Slug)
		if !box.ValidRepoSlug(r.Slug) || seen[key] || r.DefaultBranch == "" || strings.ContainsAny(r.DefaultBranch, " \t\n") {
			continue
		}
		seen[key] = true
		res.Repos = append(res.Repos, box.Candidate{Slug: r.Slug, Base: r.DefaultBranch, Private: r.Private})
	}
	sort.Slice(res.Repos, func(i, j int) bool { return strings.ToLower(res.Repos[i].Slug) < strings.ToLower(res.Repos[j].Slug) })
	for _, n := range list.Notes {
		if n = strings.Join(strings.Fields(n), " "); n != "" {
			res.Notes = append(res.Notes, n)
		}
	}
	doc, err := ReadAdmin(e, a.File)
	if err != nil {
		return nil, err
	}
	managed := map[string]bool{}
	for _, slug := range box.ConfigFrom(doc).RepoSlugs() {
		managed[strings.ToLower(slug)] = true
	}
	for i := range res.Repos {
		res.Repos[i].Managed = managed[strings.ToLower(res.Repos[i].Slug)]
	}
	return res, nil
}

type Inspected struct {
	box.Inspection
	// Preparer: the box's extension that would prepare a runtime-pinning repository when none installed does.
	Preparer string `json:"preparer,omitempty"`
}

func (r *Inspected) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "%s  default branch %s  %s\n", r.Slug, r.Base, r.Visibility)
	if r.Empty {
		fmt.Fprintln(w, "  empty: no commits yet, nothing to propose")
	}
	for _, c := range r.Proposal.Setup {
		fmt.Fprintf(w, "  setup: %s\n", c)
	}
	for _, c := range r.Proposal.Test {
		fmt.Fprintf(w, "  test:  %s\n", c)
	}
	if len(r.Proposal.Needs) > 0 {
		fmt.Fprintf(w, "  needs: %s\n", strings.Join(r.Proposal.Needs, ", "))
	}
	if r.Preparer != "" {
		fmt.Fprintf(w, "  runtimes: pinned. The %s extension installs them. Run sudo abox ext add %s to add it\n", r.Preparer, r.Preparer)
	}
}

// InspectOf: the default branch, visibility, root and detect files, and the commands they propose.
func InspectOf(ctx context.Context, e *flow.Env, slug string) (*Inspected, error) {
	p, err := e.BoxPaths(ctx, true)
	if err != nil {
		return nil, err
	}
	h, err := repoHost(e, p)
	if err != nil {
		return nil, err
	}
	st, err := h.Repo(ctx, slug)
	if err != nil {
		return nil, hostError(err)
	}
	if !st.Exists || st.DefaultBranch == "" {
		return nil, fmt.Errorf("the repo host returned nothing about %s", slug)
	}
	files, err := h.Files(ctx, slug, box.DetectFiles)
	if err != nil {
		return nil, hostError(err)
	}
	in := box.Inspection{Slug: slug, Base: st.DefaultBranch, Visibility: VisibilityWord(st.Private != nil && *st.Private), Empty: files.Empty,
		Files: box.RepoFiles{Names: map[string]bool{}, Text: map[string]string{}}}
	rootFiles := map[string]bool{}
	for _, entry := range files.Root {
		if entry.Name != "" && !strings.ContainsAny(entry.Name, "/\x00") {
			in.Files.Names[entry.Name] = true
			rootFiles[entry.Name] = rootFiles[entry.Name] || entry.Type == "file"
		}
	}
	for _, f := range files.Files {
		if rootFiles[f.Name] && slices.Contains(box.DetectFiles, f.Name) && len(f.Text) <= box.DetectFileMax {
			in.Files.Text[f.Name] = f.Text
		}
	}
	in.Proposal = box.DetectCommands(in.Files)
	res := &Inspected{Inspection: in}
	if in.Proposal.Pins {
		res.Preparer = preparer(e, p)
	}
	return res, nil
}

func preparer(e *flow.Env, p box.Paths) string {
	prepares := func(m *ext.Manifest) bool { return m != nil && m.Repo != nil && len(m.Repo.Prepare) > 0 }
	cat, _ := apply.Catalog(e.FS, p.Tree, p)
	var state ext.State
	if in, err := box.LoadInstance(e.FS, p.Instance); err == nil {
		state, _ = ext.StateOf(in)
	}
	for id, rec := range state {
		if rec.Settled() && prepares(ext.RecordedOr(rec, cat[id])) {
			return ""
		}
	}
	for _, id := range cat.IDs() {
		if prepares(cat[id]) {
			return id
		}
	}
	return ""
}
