package repoflow

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
)

// The projects' flows (projects[] in the admin's file), shared by `abox project` and the projects.* operations: each
// edit is checked in plain words first (projectchecks.go), then validated before it is written (EditAdmin).

const noAdmin = "no admin configuration at FILE. Run the installer first"

// NoProject: the refusal for a name no project has.
func NoProject(name string) error {
	return fmt.Errorf("no project named %s. Run abox project list to see them", name)
}

// ProjectAdded: what AddProject wrote.
type ProjectAdded struct {
	Name  string   `json:"name"`
	Repos []string `json:"repos"`
}

func (r *ProjectAdded) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "added project %s (%s)\n", r.Name, strings.Join(r.Repos, ", "))
}

// ProjectSet: the project SetProject changed and what (as ProjectFieldNames says it, a move as "moved R from P"); the
// repositories it took from other projects.
type ProjectSet struct {
	Name   string   `json:"name"`
	Fields []string `json:"fields"`
	Moves  []Move   `json:"moves,omitempty"`
}

func (r *ProjectSet) Human(w io.Writer, _ *render.Renderer) {
	if len(r.Fields) == 0 {
		fmt.Fprintf(w, "applied project %s as configured\n", r.Name)
		return
	}
	fmt.Fprintf(w, "updated project %s (%s)\n", r.Name, strings.Join(r.Fields, "; "))
}

// ProjectRemoved: the project RemoveProject dropped.
type ProjectRemoved struct {
	Name string `json:"name"`
}

func (r *ProjectRemoved) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "removed project %s\n", r.Name)
}

// NewProject: a project to add; a field's 0 leaves it out. Renames: the renames file's lines (box.ReadProjectRenames),
// so a name renamed away is refused.
type NewProject struct {
	Name                        string
	Repos                       []string
	MaxParallelRuns, TimeoutMin int
	Renames                     []box.ProjectRename
	// Words: the installed extensions' command words, each to its extension's id (ExtensionWords).
	Words map[string]string
}

// ExtensionWords: the installed extensions' declared command words, each to its extension's id, so a project's name
// keeps `abox NAME` one meaning; none when the box's record cannot be read.
func ExtensionWords(readFile func(string) ([]byte, error), p box.Paths) map[string]string {
	out := map[string]string{}
	data, err := readFile(p.Instance)
	if err != nil {
		return out
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return out
	}
	state, err := ext.StateOf(in)
	if err != nil {
		return out
	}
	for id, inst := range state {
		if m := ext.RecordedOr(inst, nil); m != nil && m.Commands != nil {
			out[m.Commands.Word] = id
		}
	}
	return out
}

// projectRenames: the renames file's lines, for a preview's refusal of a name renamed away.
func projectRenames(ctx context.Context, e *flow.Env) ([]box.ProjectRename, error) {
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return nil, err
	}
	return box.ReadProjectRenames(e.FS.ReadFile, p)
}

// PreviewAddProject checks p against the admin's file and says what adding it writes; it writes nothing (the
// projects.add operation does, planned).
func PreviewAddProject(ctx context.Context, e *flow.Env, p NewProject) (*ProjectAdded, error) {
	var added *ProjectAdded
	renames, err := projectRenames(ctx, e)
	if err != nil {
		return nil, err
	}
	p.Renames = renames
	if bp, err := e.BoxPaths(ctx, false); err == nil {
		p.Words = ExtensionWords(e.FS.ReadFile, bp)
	}
	err = Preview(ctx, e, func(doc any, file string) (err error) {
		added, err = WithProject(doc, p, file)
		return err
	})
	return added, err
}

// WithProject adds p to doc, each member written as repos[] writes it; a bad name, a member not configured or in
// another project is refused first (checkNewProject).
func WithProject(doc any, p NewProject, file string) (*ProjectAdded, error) {
	members := asConfigured(doc, p.Repos)
	if err := checkNewProject(box.ConfigFrom(doc), NewProject{Name: p.Name, Repos: members, Renames: p.Renames, Words: p.Words}, ""); err != nil {
		return nil, err
	}
	if !box.EditConfig(doc).AddProject(p.Name, members, p.MaxParallelRuns, p.TimeoutMin) {
		return nil, fmt.Errorf("could not update %s: the projects key is not a list", file)
	}
	return &ProjectAdded{Name: p.Name, Repos: members}, nil
}

func asConfigured(doc any, slugs []string) []string {
	c := box.ConfigFrom(doc)
	out := make([]string, 0, len(slugs))
	for _, s := range slugs {
		if configured, ok := c.RepoSlug(s); ok {
			s = configured
		}
		out = append(out, s)
	}
	return out
}

// PreviewSetProject checks f against the admin's file and says what it changes (with f.Move, the repositories it takes
// from other projects); it writes nothing (the projects.set operation does, planned).
func PreviewSetProject(ctx context.Context, e *flow.Env, name string, f box.ProjectFields) (*ProjectSet, error) {
	var set *ProjectSet
	err := Preview(ctx, e, func(doc any, file string) (err error) {
		set, err = WithProjectFields(doc, name, f, file)
		return err
	})
	return set, err
}

// WithProjectFields changes the project called name in doc; added members are written as repos[] writes them. With
// f.Move, a member of another project leaves it in the same edit (checkSet refuses one that would empty it).
func WithProjectFields(doc any, name string, f box.ProjectFields, file string) (*ProjectSet, error) {
	f.Add = asConfigured(doc, f.Add)
	c := box.ConfigFrom(doc)
	if err := CheckHarness(c, f.Harness); err != nil {
		return nil, err
	}
	var moves []Move
	if project, ok := c.ProjectNamed(name); ok {
		var err error
		if moves, err = checkSet(c, project, f); err != nil {
			return nil, err
		}
	}
	d := box.EditConfig(doc)
	for _, m := range moves {
		d.SetProject(m.From, box.ProjectFields{Remove: []string{m.Repo}})
	}
	found, ok := d.SetProject(name, f)
	switch {
	case !ok:
		return nil, fmt.Errorf("could not update %s: the projects key is not a list", file)
	case !found:
		return nil, NoProject(name)
	}
	return &ProjectSet{Name: name, Fields: setNames(f, moves), Moves: moves}, nil
}

// PreviewRemoveProject checks that the project called name exists; it writes nothing (projects.remove does, planned).
func PreviewRemoveProject(ctx context.Context, e *flow.Env, name string) (*ProjectRemoved, error) {
	err := Preview(ctx, e, func(doc any, file string) error { return WithoutProject(doc, name, file) })
	if err != nil {
		return nil, err
	}
	return &ProjectRemoved{Name: name}, nil
}

func WithoutProject(doc any, name, file string) error {
	found, ok := box.EditConfig(doc).DropProject(name)
	switch {
	case !ok:
		return fmt.Errorf("could not update %s: the projects key is not a list", file)
	case !found:
		return NoProject(name)
	}
	return nil
}

// ProjectRenamed: the project RenameProject renamed.
type ProjectRenamed struct {
	Name string `json:"name"`
	New  string `json:"new"`
}

func (r *ProjectRenamed) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "renamed project %s to %s\n", r.Name, r.New)
}

// PreviewRenameProject checks the rename against the admin's file; it writes nothing (projects.rename does, planned).
func PreviewRenameProject(ctx context.Context, e *flow.Env, name, next string) (*ProjectRenamed, error) {
	renames, err := projectRenames(ctx, e)
	if err != nil {
		return nil, err
	}
	var words map[string]string
	if bp, err := e.BoxPaths(ctx, false); err == nil {
		words = ExtensionWords(e.FS.ReadFile, bp)
	}
	err = Preview(ctx, e, func(doc any, file string) error { return WithProjectRenamed(doc, name, next, renames, words, file) })
	if err != nil {
		return nil, err
	}
	return &ProjectRenamed{Name: name, New: next}, nil
}

// WithProjectRenamed gives the project called name the name next in doc; next passes a new project's checks (valid,
// not an abox command, not taken, not renamed away unless to this project).
func WithProjectRenamed(doc any, name, next string, renames []box.ProjectRename, words map[string]string, file string) error {
	c := box.ConfigFrom(doc)
	if !hasProject(c, name) {
		return NoProject(name)
	}
	if err := checkNewProject(c, NewProject{Name: next, Renames: renames, Words: words}, name); err != nil {
		return err
	}
	found, ok := box.EditConfig(doc).RenameProject(name, next)
	switch {
	case !ok:
		return fmt.Errorf("could not update %s: the projects key is not a list", file)
	case !found:
		return NoProject(name)
	}
	return nil
}

// ProjectEntry: a project as `list` and `show` give it: its fields as written and its effective time limit.
type ProjectEntry struct {
	Name            string      `json:"name"`
	Repos           []string    `json:"repos"`
	MaxParallelRuns json.Number `json:"max_parallel_runs,omitempty"`
	TimeoutMin      json.Number `json:"timeout_min,omitempty"`
	// EffectiveTimeoutMin: timeout_min, else the largest of its members' ("" when none is configured).
	EffectiveTimeoutMin json.Number `json:"effective_timeout_min,omitempty"`
	// Harness: the harness its runs start on ("": none of its own, the default).
	Harness string `json:"harness,omitempty"`
}

func (p *ProjectEntry) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "%s: %s\n", p.Name, strings.Join(p.Repos, ", "))
	if p.MaxParallelRuns != "" {
		fmt.Fprintf(w, "  max_parallel_runs: %s\n", p.MaxParallelRuns)
	}
	if p.EffectiveTimeoutMin != "" {
		own := " (its members')"
		if p.TimeoutMin != "" {
			own = ""
		}
		fmt.Fprintf(w, "  timeout_min: %s%s\n", p.EffectiveTimeoutMin, own)
	}
	if p.Harness != "" {
		fmt.Fprintf(w, "  harness: %s\n", render.Safe(p.Harness))
	}
}

// ProjectList: every project, in the file's order.
type ProjectList struct {
	Projects []ProjectEntry `json:"projects"`
}

func (l *ProjectList) Human(w io.Writer, r *render.Renderer) {
	if len(l.Projects) == 0 {
		fmt.Fprintln(w, "no projects. Run abox project add NAME OWNER/REPO... to add one")
		return
	}
	for i := range l.Projects {
		l.Projects[i].Human(w, r)
	}
}

// Named: the project called name, or NoProject.
func (l *ProjectList) Named(name string) (*ProjectEntry, error) {
	for i := range l.Projects {
		if l.Projects[i].Name == name {
			return &l.Projects[i], nil
		}
	}
	return nil, NoProject(name)
}

// ProjectsOf: doc's projects.
func ProjectsOf(doc any) *ProjectList {
	out := &ProjectList{Projects: []ProjectEntry{}}
	for _, p := range box.ConfigFrom(doc).Projects {
		repos := p.Repos
		if repos == nil {
			repos = []string{}
		}
		out.Projects = append(out.Projects, ProjectEntry{Name: p.Name, Repos: repos,
			MaxParallelRuns: json.Number(p.MaxParallelRuns), TimeoutMin: json.Number(p.OwnTimeoutMin()),
			EffectiveTimeoutMin: json.Number(p.TimeoutMin()), Harness: p.Harness})
	}
	return out
}

// ReadProjects: the admin's file's projects.
func ReadProjects(ctx context.Context, e *flow.Env) (*ProjectList, error) {
	_, a, err := Start(ctx, e, noAdmin)
	if err != nil {
		return nil, err
	}
	doc, err := ReadAdmin(e, a.File)
	if err != nil {
		return nil, err
	}
	return ProjectsOf(doc), nil
}
