// Package repoflow is the repositories' flows, shared by the CLI and the operations.
package repoflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/testhooks"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The repository verbs' code: the admin's file read and written, an entry added (the repo host asked first) or removed.

type AddRequest struct {
	Base        string
	Setup, Test []string
}

func Start(ctx context.Context, e *flow.Env, missing string) (box.Paths, sys.Admin, error) {
	p, err := e.BoxPaths(ctx, true)
	if err != nil {
		return p, sys.Admin{}, err
	}
	e.WarnNoModel(p)
	a, err := e.Admin(ctx, p)
	if err != nil {
		return p, a, err
	}
	if info, err := e.FS.Stat(a.File); err != nil || !info.Mode().IsRegular() {
		return p, a, errors.New(strings.ReplaceAll(missing, "FILE", a.File))
	}
	return p, a, nil
}

func ReadAdmin(e *flow.Env, file string) (any, error) {
	data, err := e.FS.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("could not read %s: %w", file, err)
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil, fmt.Errorf("could not update %s: it is not valid JSON", file)
	}
	return doc, nil
}

// WriteAdmin validates and atomically replaces the admin's file (0600, the admin's); nothing on invalid.
func WriteAdmin(e *flow.Env, file string, doc any) error {
	data := box.Format(doc)
	if _, bad := box.CheckConfig(file, data); bad != nil {
		fmt.Fprintln(e.Err, strings.Join(bad, "\n"))
		return errors.New("the edited configuration is not valid, so nothing was changed")
	}
	uid, gid := -1, -1
	if e.IsRoot != nil && e.IsRoot() {
		if info, err := e.FS.Stat(filepath.Dir(file)); err == nil {
			if u, g, ok := sys.FileOwner(info); ok && u != 0 {
				uid, gid = u, g
			}
		}
	}
	if err := e.FS.WriteFileAs(file, data, 0o600, uid, gid); err != nil {
		return fmt.Errorf("could not update %s: %w", file, err)
	}
	return nil
}

type Added struct {
	Slug       string `json:"slug"`
	Base       string `json:"base"`
	Probed     bool   `json:"probed"`
	Visibility string `json:"visibility,omitempty"`

	later     bool   // not asked for want of sudo: the doctor checks the access after the apply
	unchecked string // not asked, and why (no repo host is bound): the base is a guess
	// unconnected: not asked because no credential the repo host's mode uses is sealed (the whole warning)
	unconnected string
}

// Human: the entry added (the command says Note first, as a warning).
func (r *Added) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "added %s (base %s)\n", r.Slug, r.Base)
}

// Note: why the repo host was not asked about the repository, "" when it was.
func (r *Added) Note() string {
	switch {
	case r.unconnected != "":
		return r.unconnected
	case r.later:
		return "not checked with the repo host, because that needs sudo. Run sudo abox doctor after you apply it"
	case r.unchecked != "":
		return "not checked: " + r.unchecked
	}
	return ""
}

// noRepoHost: why a repository was not checked when no repo host is installed, the catalog's providers named.
func noRepoHost(e *flow.Env, p box.Paths) string {
	cat, _ := apply.Catalog(e.FS, p.Tree, p)
	return "t" + ext.NoProvider(ext.RepoHostContract, cat.ProvidersOf(ext.RepoHostContract), "")[1:] // after "not checked: "
}

type Addition struct {
	Added *Added
	Entry *box.Object
	Found map[string]string
}

func ResolveAdd(ctx context.Context, e *flow.Env, p box.Paths, slug string, r *AddRequest) (*Addition, error) {
	res := &Added{Slug: slug, Base: r.Base}
	// the repo host is asked only with sudo: its socket is root's and its group's
	root := (e.IsRoot != nil && e.IsRoot()) || testhooks.Test(e.Getenv)
	res.later = !root
	var found map[string]string
	if root {
		h, err := repoHost(e, p)
		switch {
		case errors.Is(err, sys.ErrNoRepoHost):
			res.unchecked = noRepoHost(e, p)
		case err != nil:
			return nil, err
		default:
			if name, sealed, setup := hostCredential(e, p, h.Provider); name != "" && !sealed {
				// a fresh box: added unchecked (the doctor checks it once the box is connected)
				res.unconnected = fmt.Sprintf("%s was not checked with %s, because the box is not connected yet. Run %s, then sudo abox doctor",
					slug, apply.HostTitle(e.FS, p, h.Provider), setup)
				break
			}
			var base string
			var private *bool
			e.Step("Asking the repo host about "+slug, func() (bool, string) {
				if base, private, err = askRepo(ctx, h, slug, func() string { return apply.HostTitle(e.FS, p, h.Provider) }); err != nil {
					return false, "" // the error says why
				}
				return true, seenWords(slug, base, private)
			})
			if err != nil {
				return nil, err
			}
			res.Probed = true
			if res.Base == "" {
				res.Base = base
			}
			if private != nil {
				res.Visibility = VisibilityWord(*private)
				found = map[string]string{strings.ToLower(slug): res.Visibility}
			}
		}
	}
	if res.Base == "" {
		res.Base = "main"
	}
	entry := box.DefaultRepo(slug, res.Base, NonEmpty(r.Setup))
	if test := NonEmpty(r.Test); len(test) > 0 {
		box.SetRepoTest(entry, test)
	}
	return &Addition{Added: res, Entry: entry, Found: found}, nil
}

// seenWords: the step's line when the repo host answered: "The repo host sees o/r · default branch main, private".
func seenWords(slug, base string, private *bool) string {
	words := "The repo host sees " + slug + " · default branch " + base
	if private != nil {
		words += ", " + VisibilityWord(*private)
	}
	return words
}

// askRepo asks whether the host's credential reaches the repository: its default branch and visibility; then whether
// the box can push there (access, else repo's can_push for a host without it). title: the host's name, for a refusal.
func askRepo(ctx context.Context, h *sys.RepoHost, slug string, title func() string) (string, *bool, error) {
	st, err := h.Repo(ctx, slug)
	switch {
	case err != nil && sys.RepoHostAnswered(err):
		return "", nil, fmt.Errorf("the repo host refused %s (%s), so nothing was changed", slug, sys.RepoHostWords(err))
	case err != nil:
		return "", nil, fmt.Errorf("could not ask the repo host about %s (%v), so nothing was changed", slug, err)
	case !st.Exists:
		return "", nil, fmt.Errorf("the repo host refused %s, because the box's credential sees no such repository. Nothing was changed", slug)
	case st.DefaultBranch == "" || strings.ContainsAny(st.DefaultBranch, " \t\n"):
		return "", nil, fmt.Errorf("the repo host named no default branch for %s, so nothing was changed", slug)
	}
	access, err := h.Access(ctx, slug, true)
	var e *sys.RepoHostError
	switch {
	case errors.Is(err, sys.ErrNoAccessRead):
		if !st.CanPush {
			return "", nil, cannotPush(title(), slug, sys.RepoAccess{})
		}
	case errors.As(err, &e) && (e.Kind == "auth" || e.Kind == "refused"):
		return "", nil, fmt.Errorf("the repo host refused %s (%s), so nothing was changed", slug, sys.RepoHostWords(err))
	case err != nil:
		// transient, rate or no answer: as for an unreachable host
		return "", nil, fmt.Errorf("could not ask the repo host about %s (%s), so nothing was changed", slug, sys.RepoHostWords(err))
	case !access.Push.OK:
		return "", nil, cannotPush(title(), slug, access)
	}
	return st.DefaultBranch, st.Private, nil
}

// cannotPush: the refusal of a repository the box cannot push to, built from who the credential acts as and its name
// in the provider's words (sys.CredentialSubject; no login: a host without the access read), then the host's fix as
// its own sentence.
func cannotPush(title, slug string, a sys.RepoAccess) error {
	words := title + " refused " + slug + "."
	switch who := sys.CredentialSubject(a.Credential); {
	case a.Login != "":
		words += fmt.Sprintf(" %s acts as %s, and %s cannot push to %s.", who, a.Login, a.Login, slug)
	default:
		words += fmt.Sprintf(" %s cannot push to %s.", who, slug)
	}
	if why := strings.TrimSpace(a.Push.Why); why != "" {
		words += " " + strings.TrimSuffix(why, ".") + "."
	}
	return errors.New(words + " Nothing was changed")
}

// RecordVisibility caches what the host said, and warns when the enabled repositories are both public and private.
func (add *Addition) RecordVisibility(ctx context.Context, e *flow.Env, p box.Paths, doc any) {
	if add.Added.Visibility != "" {
		warnMix(ctx, e, p, doc, add.Added.Slug, add.Found)
	}
}

// EditAdmin edits the admin's file under its adminfiles lock (`config edit` and the web never write under each other).
// Preview runs edit on the admin's file as read and writes nothing: a verb's plain checks, then the configuration's
// (box.CheckConfig, as a write runs them), before the operation plans the same edit.
func Preview(ctx context.Context, e *flow.Env, edit func(doc any, file string) error) error {
	_, a, err := Start(ctx, e, noAdmin)
	if err != nil {
		return err
	}
	doc, err := ReadAdmin(e, a.File)
	if err != nil {
		return err
	}
	if err := edit(doc, a.File); err != nil {
		return err
	}
	if _, bad := box.CheckConfig(a.File, box.Format(doc)); bad != nil {
		fmt.Fprintln(e.Err, strings.Join(bad, "\n"))
		return errors.New("the edited configuration is not valid, so nothing was changed")
	}
	return nil
}

func EditAdmin(ctx context.Context, e *flow.Env, a sys.Admin, edit func(doc any) error) (any, error) {
	held, err := (&adminfiles.Flow{Env: e, Admin: a}).Hold(ctx, "config", a.File, adminfiles.Holder{})
	if err != nil {
		return nil, err
	}
	defer held.Release()
	doc, err := ReadAdmin(e, a.File)
	if err != nil {
		return nil, err
	}
	if err := edit(doc); err != nil {
		return nil, err
	}
	if err := WriteAdmin(e, a.File, doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// AddRepo writes slug's entry, not applied: the wizard's edit, which the wizard applies after the values.
func AddRepo(ctx context.Context, e *flow.Env, slug string, r *AddRequest) (*Added, error) {
	p, a, err := Start(ctx, e, "no admin configuration at FILE. Run the installer first")
	if err != nil {
		return nil, err
	}
	add, err := ResolveAdd(ctx, e, p, slug, r)
	if err != nil {
		return nil, err
	}
	doc, err := EditAdmin(ctx, e, a, func(doc any) error {
		if !box.EditConfig(doc).AddRepo(add.Entry) {
			return fmt.Errorf("could not update %s: the repos key is not a list", a.File)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	add.RecordVisibility(ctx, e, p, doc)
	return add.Added, nil
}

// PreviewAddRepo asks the repo host about slug and checks its entry; it writes nothing (repos.add does, planned).
func PreviewAddRepo(ctx context.Context, e *flow.Env, slug string, r *AddRequest) (*Added, error) {
	p, _, err := Start(ctx, e, noAdmin)
	if err != nil {
		return nil, err
	}
	add, err := ResolveAdd(ctx, e, p, slug, r)
	if err != nil {
		return nil, err
	}
	err = Preview(ctx, e, func(doc any, file string) error {
		if !box.EditConfig(doc).AddRepo(add.Entry) {
			return fmt.Errorf("could not update %s: the repos key is not a list", file)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return add.Added, nil
}

// PreviewRemoveRepo checks that slug may be removed; it writes nothing (repos.remove does, planned).
func PreviewRemoveRepo(ctx context.Context, e *flow.Env, slug string) (*Removed, error) {
	if err := Preview(ctx, e, func(doc any, file string) error { return Without(doc, slug, file) }); err != nil {
		return nil, err
	}
	return &Removed{Slug: slug}, nil
}

// Without drops slug's entry; a project's member is refused first, naming the command that takes it out: the
// project's removal when it is the only member (a project keeps one member or more).
func Without(doc any, slug, file string) error {
	if p, in := box.ConfigFrom(doc).ProjectOf(slug); in {
		if len(p.Repos) == 1 {
			return fmt.Errorf("%s is the only member of the project %s. Run abox project remove %s first", slug, p.Name, p.Name)
		}
		return fmt.Errorf("%s is in the project %s. Run abox project set %s --remove %s first", slug, p.Name, p.Name, slug)
	}
	found, ok := box.EditConfig(doc).DropRepo(slug)
	switch {
	case !ok:
		return fmt.Errorf("could not update %s: the repos key is not a list", file)
	case !found:
		return fmt.Errorf("%s is not configured", slug)
	}
	return nil
}

type Set struct {
	Slug   string   `json:"slug"`
	Fields []string `json:"fields"`
}

func (r *Set) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "updated %s (%s)\n", r.Slug, strings.Join(r.Fields, ", "))
}

// PreviewSetRepo checks f against slug's entry; it writes nothing (repos.set does, planned).
func PreviewSetRepo(ctx context.Context, e *flow.Env, slug string, f box.RepoFields) (*Set, error) {
	if err := Preview(ctx, e, func(doc any, file string) error { return WithFields(doc, slug, f, file) }); err != nil {
		return nil, err
	}
	return &Set{Slug: slug, Fields: FieldNames(f)}, nil
}

func WithFields(doc any, slug string, f box.RepoFields, file string) error {
	if err := CheckHarness(box.ConfigFrom(doc), f.Harness); err != nil {
		return err
	}
	found, ok := box.EditConfig(doc).SetRepoFields(slug, f)
	switch {
	case !ok:
		return fmt.Errorf("could not update %s: the repos key is not a list", file)
	case !found:
		return fmt.Errorf("%s is not configured. Run abox repos add %s to add it", slug, slug)
	}
	return nil
}

func FieldNames(f box.RepoFields) []string {
	var out []string
	for _, x := range []struct {
		name string
		set  bool
	}{{"base", f.Base != nil}, {"setup", f.Setup != nil}, {"test", f.Test != nil}, {"timeout_min", f.TimeoutMin != nil},
		{"enabled", f.Enabled != nil}, {"max_parallel_runs", f.MaxParallelRuns != nil}, {"harness", f.Harness != nil},
		{"new_thread_hint", f.NewThreadHint != nil}, {"plan_first", f.PlanFirst != nil}, {"keep_plan", f.KeepPlan != nil},
		{"plan_folder", f.PlanFolder != nil}, {"handoff_tokens", f.HandoffTokens != nil}} {
		if x.set {
			out = append(out, x.name)
		}
	}
	return out
}

func NonEmpty(cmds []string) []string {
	out := []string{}
	for _, c := range cmds {
		if c != "" {
			out = append(out, c)
		}
	}
	return out
}

func warnMix(ctx context.Context, e *flow.Env, p box.Paths, doc any, slug string, found map[string]string) {
	if err := apply.New(ctx, e.Session, p, e.IsRoot != nil && e.IsRoot()).RecordVisibility(found); err != nil {
		fmt.Fprintf(e.Err, "abox: warning: could not record the repository's visibility: %v\n", err)
	}
	known := apply.KnownVisibility(e.FS, p)
	for k, v := range found {
		known[k] = v
	}
	public, private := box.VisibilityMix(box.ConfigFrom(doc).EnabledRepoSlugs(), known)
	if len(public) > 0 && len(private) > 0 {
		fmt.Fprintf(e.Err, "abox: warning: %s Public: %s; private: %s.\n", box.VisibilityWarning, strings.Join(public, ", "), strings.Join(private, ", "))
	}
}

type Removed struct {
	Slug string `json:"slug"`
}

func (r *Removed) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "removed %s\n", r.Slug)
}
