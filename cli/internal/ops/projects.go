package ops

import (
	"context"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// The projects' operations (projects[] in the admin's file), each write planned first and sensitive, as the
// repositories' are: a project says which repositories the agents work on together. Validation (box.Validate) refuses
// a bad name or a member not in repos in the plan; the flow's refusals reach the web as `abox project` says them.

func init() {
	register(
		&Op{Name: "projects.list", Root: true, Timeout: time.Minute, Decode: strict[NoArgs], Run: typed(projectsList)},
		&Op{Name: "projects.add", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout,
			Decode: strict[ProjectAddArgs], Run: typed(projectsAdd), AuditArgs: projectAudit},
		&Op{Name: "projects.set", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout,
			Decode: strict[ProjectSetArgs], Run: typed(projectsSet), AuditArgs: projectAudit},
		&Op{Name: "projects.remove", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout,
			Decode: strict[ProjectRemoveArgs], Run: typed(projectsRemove), AuditArgs: projectAudit},
	)
}

type ProjectsList struct {
	File     string         `json:"file"`
	Projects []ProjectEntry `json:"projects"`
}

// ProjectEntry: a project as `abox project list --json` gives it, and whether the deployed configuration holds it
// as it is.
type ProjectEntry struct {
	repoflow.ProjectEntry
	Deployed bool `json:"deployed"`
}

func projectsList(ctx context.Context, d Deps, _ NoArgs) (*ProjectsList, error) {
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	data, err := d.S.FS.ReadFile(a.File)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: "no admin configuration at " + a.File + ". Run the installer first", Err: err}
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil, Refused("%s is not valid JSON. config.read shows it", a.File)
	}
	deployed := apply.ReadConfig(d.S.FS, d.P.ConfigDeployed)
	mine := box.ConfigFrom(doc)
	res := &ProjectsList{File: a.File, Projects: []ProjectEntry{}}
	for i, p := range repoflow.ProjectsOf(doc).Projects {
		res.Projects = append(res.Projects, ProjectEntry{ProjectEntry: p, Deployed: SameProject(mine.Projects[i], deployed)})
	}
	return res, nil
}

// SameProject: the deployed configuration has a project called p's name with p's members and fields (the web's
// badge and abox project show's "not applied yet").
func SameProject(p box.Project, deployed *box.Config) bool {
	if deployed == nil {
		return false
	}
	q, ok := deployed.ProjectNamed(p.Name)
	if !ok || len(q.Repos) != len(p.Repos) || q.MaxParallelRuns != p.MaxParallelRuns || q.OwnTimeoutMin() != p.OwnTimeoutMin() ||
		q.Harness != p.Harness {
		return false
	}
	for i := range p.Repos {
		if !strings.EqualFold(p.Repos[i], q.Repos[i]) {
			return false
		}
	}
	return true
}

// projectAudit names the project and its members (each a well-formed slug), never anything else.
func projectAudit(args any) map[string]any {
	out := map[string]any{}
	members := func(key string, slugs []string) {
		var ok []string
		for _, s := range slugs {
			if box.ValidRepoSlug(s) {
				ok = append(ok, s)
			}
		}
		if len(ok) > 0 {
			out[key] = strings.Join(ok, ",")
		}
	}
	var name, step string
	switch a := args.(type) {
	case ProjectAddArgs:
		name, step = a.Name, a.Step
		members("repos", a.Repos)
	case ProjectSetArgs:
		name, step = a.Name, a.Step
		members("add", a.Add)
		members("remove", a.Remove)
		if a.Move {
			out["move"] = true
		}
		if h, err := harnessField(a.Harness); err == nil && h != nil {
			out["harness"] = *h
		}
	case ProjectRemoveArgs:
		name, step = a.Name, a.Step
	default:
		return nil
	}
	if auditWord.MatchString(name) {
		out["name"] = name
	}
	if step == StepPlan || step == StepApply {
		out["step"] = step
	}
	return out
}

// ProjectAddArgs: a field's 0 (or absence) leaves it out of the project.
type ProjectAddArgs struct {
	Name            string   `json:"name"`
	Repos           []string `json:"repos"`
	MaxParallelRuns int      `json:"max_parallel_runs"`
	TimeoutMin      int      `json:"timeout_min"`
	Step            string   `json:"step"`
	Digest          string   `json:"digest"`
}

func projectsAdd(ctx context.Context, d Deps, args ProjectAddArgs) (any, error) {
	if len(args.Repos) == 0 {
		return nil, BadRequest("repos names one or more repositories (OWNER/REPO)")
	}
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	renames, err := box.ReadProjectRenames(d.S.FS.ReadFile, d.P)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	p := repoflow.NewProject{Name: args.Name, Repos: args.Repos, MaxParallelRuns: args.MaxParallelRuns, TimeoutMin: args.TimeoutMin,
		Renames: renames, Words: repoflow.ExtensionWords(d.S.FS.ReadFile, d.P)}
	return planned(ctx, d, args.Step, args.Digest, docEdit(a.File, func(doc any) error {
		_, err := repoflow.WithProject(doc, p, a.File)
		return err
	}))
}

// ProjectSetArgs: members added and removed; a field's 0 removes the project's own value, absent leaves it.
type ProjectSetArgs struct {
	Name            string   `json:"name"`
	Add             []string `json:"add"`
	Remove          []string `json:"remove"`
	MaxParallelRuns *int     `json:"max_parallel_runs"`
	TimeoutMin      *int     `json:"timeout_min"`
	// Harness: its runs' harness, a harness's id or alias; "" removes it (the default); absent leaves it.
	Harness *string `json:"harness"`
	// Move: an added repository in another project leaves it for this one (refused without it).
	Move   bool   `json:"move"`
	Step   string `json:"step"`
	Digest string `json:"digest"`
}

func projectsSet(ctx context.Context, d Deps, args ProjectSetArgs) (any, error) {
	// no change: the project as configured is planned and applied (abox project show's "not applied yet")
	harness, err := harnessField(args.Harness)
	if err != nil {
		return nil, err
	}
	f := box.ProjectFields{Add: args.Add, Remove: args.Remove, MaxParallelRuns: args.MaxParallelRuns, TimeoutMin: args.TimeoutMin,
		Harness: harness, Move: args.Move}
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	var moves []repoflow.Move
	res, err := planned(ctx, d, args.Step, args.Digest, docEdit(a.File, func(doc any) error {
		set, err := repoflow.WithProjectFields(doc, args.Name, f, a.File)
		if err != nil {
			return err
		}
		moves = set.Moves
		return movesHeld(d, moves)
	}))
	switch r := res.(type) {
	case *Planned:
		r.Moves = moves
	case *ConfigApplied:
		r.Moves = moves
	}
	return res, err
}

type ProjectRemoveArgs struct {
	Name   string `json:"name"`
	Step   string `json:"step"`
	Digest string `json:"digest"`
}

func projectsRemove(ctx context.Context, d Deps, args ProjectRemoveArgs) (any, error) {
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	return planned(ctx, d, args.Step, args.Digest, docEdit(a.File, func(doc any) error {
		return repoflow.WithoutProject(doc, args.Name, a.File)
	}))
}
