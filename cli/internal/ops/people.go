package ops

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// The people lists' operations (people[] in the admin's file and a project's own projects[].people), each
// write planned first and sensitive, as the projects' are: a list says who may act on the box. Validation
// (box.Validate) refuses a bad name or id in the plan; the flow's refusals reach the web as `abox people` says them.
// The audit names the person and the ids' sources, never a handle.

func init() {
	register(
		&Op{Name: "people.list", Root: true, Timeout: time.Minute, Decode: strict[NoArgs], Run: typed(peopleList)},
		&Op{Name: "people.add", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout,
			Decode: strict[PersonAddArgs], Run: typed(peopleAdd), AuditArgs: peopleAudit},
		&Op{Name: "people.remove", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout,
			Decode: strict[PersonRemoveArgs], Run: typed(peopleRemove), AuditArgs: peopleAudit},
	)
}

type PeopleList struct {
	File string `json:"file"`
	repoflow.PeopleLists
}

func peopleList(ctx context.Context, d Deps, _ NoArgs) (*PeopleList, error) {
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
	out := &PeopleList{File: a.File, PeopleLists: *repoflow.PeopleOf(doc, apply.ReadConfig(d.S.FS, d.P.ConfigDeployed))}
	out.ReadRefusals(d.P) // as root: agentd's recent refusals too
	return out, nil
}

// PersonAddArgs: Project "" is the box's list.
type PersonAddArgs struct {
	Name    string   `json:"name"`
	IDs     []string `json:"ids"`
	Project string   `json:"project"`
	Step    string   `json:"step"`
	Digest  string   `json:"digest"`
}

func peopleAdd(ctx context.Context, d Deps, args PersonAddArgs) (any, error) {
	if len(args.IDs) == 0 {
		return nil, BadRequest("ids names one or more ids (SOURCE:HANDLE)")
	}
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	ids, err := repoflow.FixIDs(ctx, d.S.FS, d.P, args.IDs)
	if err != nil {
		return nil, Refused("%s", err)
	}
	var note string
	res, err := planned(ctx, d, args.Step, args.Digest, docEdit(a.File, func(doc any) error {
		added, err := repoflow.WithPerson(doc, args.Name, ids, args.Project, a.File)
		if err == nil {
			note = added.Note
		}
		return err
	}))
	if p, ok := res.(*Planned); ok && p != nil {
		p.Note = note // the plan carries the note: the apply follows it
	}
	return res, err
}

// PersonRemoveArgs: one of Name and ID; Project "" is the box's list.
type PersonRemoveArgs struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	Project string `json:"project"`
	Step    string `json:"step"`
	Digest  string `json:"digest"`
}

func peopleRemove(ctx context.Context, d Deps, args PersonRemoveArgs) (any, error) {
	which := args.Name
	switch {
	case (args.Name == "") == (args.ID == ""):
		return nil, BadRequest("people.remove takes a name or an id, not both")
	case args.ID != "":
		if !strings.Contains(args.ID, ":") {
			return nil, BadRequest("id is SOURCE:HANDLE")
		}
		which = args.ID
	case strings.Contains(args.Name, ":"):
		return nil, BadRequest("name holds no ':'. An id goes in id")
	}
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	return planned(ctx, d, args.Step, args.Digest, docEdit(a.File, func(doc any) error {
		_, err := repoflow.WithoutPerson(doc, which, args.Project, a.File)
		return err
	}))
}

// peopleAudit names the person (a plain word), the project and the ids' sources, never a handle.
func peopleAudit(args any) map[string]any {
	out := map[string]any{}
	var name, project, step string
	var ids []string
	switch a := args.(type) {
	case PersonAddArgs:
		name, project, step, ids = a.Name, a.Project, a.Step, a.IDs
	case PersonRemoveArgs:
		name, project, step = a.Name, a.Project, a.Step
		if a.ID != "" {
			ids = []string{a.ID}
		}
	default:
		return nil
	}
	sources := map[string]bool{}
	for _, id := range ids {
		if box.ValidPersonID(id) {
			source, _, _ := strings.Cut(id, ":")
			sources[source] = true
		}
	}
	if len(sources) > 0 {
		list := make([]string, 0, len(sources))
		for s := range sources {
			list = append(list, s)
		}
		sort.Strings(list)
		out["sources"] = strings.Join(list, ",")
	}
	if auditWord.MatchString(name) {
		out["name"] = name
	}
	if auditWord.MatchString(project) {
		out["project"] = project
	}
	if step == StepPlan || step == StepApply {
		out["step"] = step
	}
	return out
}
