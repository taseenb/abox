package repoflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The people lists' flows (people[] in the admin's file, and a project's own projects[].people), shared by `abox
// people` and the people.* operations. The rules are box.Validate's (configpeople.go): an id is
// SOURCE:HANDLE, with #ACCOUNT when it is fixed (FixIDs), listed once per list (without case). A project's own list replaces the box's for its repositories.

// ListEntry: one people list as `abox people list --json` gives it. Project "" is the box's list. Deployed: the
// deployed configuration holds the same list.
type ListEntry struct {
	Project  string        `json:"project,omitempty"`
	People   []PersonEntry `json:"people"`
	Deployed bool          `json:"deployed"`
}

// PersonEntry: a person on a list, the name and the ids as written.
type PersonEntry struct {
	Name string   `json:"name"`
	IDs  []string `json:"ids"`
}

// PeopleLists: the box's list, then each project's own list, in the file's order. Refusals (`abox people list`):
// agentd's recent refusals of people not on a list, from status.json as the web's People page shows them; none: absent.
// RefusalsNeedRoot: status.json was out of reach (it is the service account's), so the list says so.
type PeopleLists struct {
	Lists            []ListEntry   `json:"lists"`
	Refusals         []box.Refusal `json:"refusals,omitempty"`
	RefusalsNeedRoot bool          `json:"refusals_need_root,omitempty"`
}

func (l *PeopleLists) Human(w io.Writer, _ *render.Renderer) {
	for _, list := range l.Lists {
		heading := "The box's list"
		if list.Project != "" {
			heading = render.Safe(list.Project) + "'s list"
		}
		if !list.Deployed {
			heading += " (not applied yet)"
		}
		fmt.Fprintln(w, heading)
		if len(list.People) == 0 {
			fmt.Fprintln(w, "  nobody. Run sudo abox people add NAME github:LOGIN to add someone")
		}
		for _, p := range list.People {
			ids := make([]string, 0, len(p.IDs))
			for _, id := range p.IDs {
				ids = append(ids, IDWords(id))
			}
			fmt.Fprintf(w, "  %s: %s\n", render.Safe(p.Name), render.Safe(strings.Join(ids, ", ")))
		}
	}
	if len(l.Refusals) > 0 {
		fmt.Fprintln(w, "Recent refusals")
	}
	for _, r := range l.Refusals {
		when := r.At
		if t, ok := render.ParseTimestamp(r.At); ok {
			when = t.UTC().Format("2006-01-02 15:04 UTC")
		}
		name := ""
		if r.Name != "" {
			name = " (" + render.Safe(r.Name) + ")"
		}
		fmt.Fprintf(w, "  %s  %s%s on %s\n", render.Safe(when), render.Safe(r.Person), name, render.Safe(r.Thread))
	}
	if l.RefusalsNeedRoot {
		fmt.Fprintln(w, "The recent refusals need root: sudo abox people list shows them.")
	}
}

// PeopleOf: doc's lists, each compared with deployed (nil: nothing is deployed).
func PeopleOf(doc any, deployed *box.Config) *PeopleLists {
	c := box.ConfigFrom(doc)
	out := &PeopleLists{Lists: []ListEntry{{People: entriesOf(c.People), Deployed: deployed != nil && samePeople(c.People, deployed.People)}}}
	for _, p := range c.Projects {
		if _, own := ownList(doc, p.Name); !own {
			continue
		}
		entry := ListEntry{Project: p.Name, People: entriesOf(p.People)}
		if deployed != nil {
			if q, ok := deployed.ProjectNamed(p.Name); ok {
				entry.Deployed = samePeople(p.People, q.People)
			}
		}
		out.Lists = append(out.Lists, entry)
	}
	return out
}

func entriesOf(people []box.Person) []PersonEntry {
	out := []PersonEntry{}
	for _, p := range people {
		ids := p.IDs
		if ids == nil {
			ids = []string{}
		}
		out = append(out, PersonEntry{Name: p.Name, IDs: ids})
	}
	return out
}

// samePeople: the same people, in the same order, with the same ids.
func samePeople(a, b []box.Person) bool {
	return slices.EqualFunc(a, b, func(x, y box.Person) bool { return x.Name == y.Name && slices.Equal(x.IDs, y.IDs) })
}

// ReadPeople: the admin's file's lists, each compared with the deployed configuration, and agentd's recent refusals.
func ReadPeople(ctx context.Context, e *flow.Env, deployed func(box.Paths) *box.Config) (*PeopleLists, error) {
	p, a, err := Start(ctx, e, noAdmin)
	if err != nil {
		return nil, err
	}
	doc, err := ReadAdmin(e, a.File)
	if err != nil {
		return nil, err
	}
	lists := PeopleOf(doc, deployed(p))
	lists.ReadRefusals(p)
	return lists, nil
}

// ReadRefusals fills l's refusals (Refusals), or says that they need root.
func (l *PeopleLists) ReadRefusals(p box.Paths) {
	refusals, err := Refusals(p)
	l.Refusals, l.RefusalsNeedRoot = refusals, err != nil
}

// Refusals: agentd's recent refusals (status.json's, newest first), the same the web's People page lists, or a
// permission error (fs.ErrPermission): the file is the service account's, which only root reads. None when
// agentd never wrote it (it never ran) or it cannot be decoded.
func Refusals(p box.Paths) ([]box.Refusal, error) {
	h, err := sys.OpenHome(p.Home, -1, -1)
	if err != nil {
		return nil, outOfReach(err)
	}
	defer func() { _ = h.Close() }()
	data, err := h.ReadRegularLimit(box.AgentdStateFile(p, "status.json"), 1<<20)
	if err != nil {
		return nil, outOfReach(err)
	}
	doc, err := box.ReadStatusDoc(data)
	if err != nil {
		return nil, nil
	}
	return doc.Refusals, nil
}

// outOfReach: err when it is a permission error, else nil (nothing to show).
func outOfReach(err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return err
	}
	return nil
}

// PersonAdded: what WithPerson wrote. Note: what a project's new list changes, for the CLI and the web.
type PersonAdded struct {
	Name    string   `json:"name"`
	IDs     []string `json:"ids"`
	Project string   `json:"project,omitempty"`
	Linked  bool     `json:"linked,omitempty"`
	Note    string   `json:"note,omitempty"`
}

func (r *PersonAdded) Human(w io.Writer, _ *render.Renderer) {
	ids := render.Safe(strings.Join(r.IDs, ", "))
	if r.Linked {
		fmt.Fprintf(w, "added %s to %s on %s\n", ids, render.Safe(r.Name), listName(r.Project))
	} else {
		fmt.Fprintf(w, "added %s (%s) to %s\n", render.Safe(r.Name), ids, listName(r.Project))
	}
	if r.Note != "" {
		fmt.Fprintln(w, render.Safe(r.Note))
	}
}

// PersonRemoved: what WithoutPerson took out: a person by name, or one id (Gone: its person went with it).
type PersonRemoved struct {
	Name    string `json:"name,omitempty"`
	ID      string `json:"id,omitempty"`
	Project string `json:"project,omitempty"`
	Gone    bool   `json:"gone,omitempty"`
}

func (r *PersonRemoved) Human(w io.Writer, _ *render.Renderer) {
	switch {
	case r.ID == "":
		fmt.Fprintf(w, "removed %s from %s\n", render.Safe(r.Name), listName(r.Project))
	case r.Gone:
		fmt.Fprintf(w, "removed %s and %s, its last id, from %s\n", render.Safe(r.Name), render.Safe(r.ID), listName(r.Project))
	default:
		fmt.Fprintf(w, "removed %s from %s on %s\n", render.Safe(r.ID), render.Safe(r.Name), listName(r.Project))
	}
}

// listName: "the box's list", or "shop's list".
func listName(project string) string {
	if project == "" {
		return "the box's list"
	}
	return render.Safe(project) + "'s list"
}

// NewListNote: the note when a person's add gives project a list of its own.
func NewListNote(project string) string {
	return fmt.Sprintf("%s had no list of its own. Now only the people on it can act on %s's repositories.", project, project)
}

// ownList: the project's people list in doc, and whether it has one ("" is the box's: absent reads as empty).
func ownList(doc any, project string) ([]any, bool) {
	root, _ := doc.(*box.Object)
	if root == nil {
		return nil, false
	}
	holder := root
	if project != "" {
		holder = projectObject(root, project)
		if holder == nil {
			return nil, false
		}
	}
	v, ok := holder.Get("people")
	if !ok || v == nil {
		return []any{}, project == ""
	}
	list, isList := v.([]any)
	return list, isList
}

// projectObject: the project called name in root's projects[], or nil.
func projectObject(root *box.Object, name string) *box.Object {
	v, _ := root.Get("projects")
	list, _ := v.([]any)
	for _, item := range list {
		if o, ok := item.(*box.Object); ok {
			if n, _ := o.Get("name"); n == name {
				return o
			}
		}
	}
	return nil
}

// listHolder: the object that holds the list to edit (the root, or the project), or a refusal for a project not there.
func listHolder(doc any, project, file string) (*box.Object, error) {
	root, _ := doc.(*box.Object)
	if root == nil {
		return nil, fmt.Errorf("could not update %s: it is not a JSON object", file)
	}
	if project == "" {
		return root, nil
	}
	if o := projectObject(root, project); o != nil {
		return o, nil
	}
	return nil, NoProject(project)
}

func personName(o any) string {
	p, _ := o.(*box.Object)
	if p == nil {
		return ""
	}
	n, _ := p.Get("name")
	s, _ := n.(string)
	return s
}

func personIDs(o any) []any {
	p, _ := o.(*box.Object)
	if p == nil {
		return nil
	}
	v, _ := p.Get("ids")
	ids, _ := v.([]any)
	return ids
}

// WithPerson adds the person name with ids to the box's list (project "") or to project's own list. A person listed
// by that name (without case) gets the ids added. An id already on the list, a bad id or a bad name is refused; but one
// that this person has without an account is replaced by the same id with one. A
// project with no list of its own gets one, and the answer's Note says what that changes.
func WithPerson(doc any, name string, ids []string, project, file string) (*PersonAdded, error) {
	holder, err := listHolder(doc, project, file)
	if err != nil {
		return nil, err
	}
	if !box.ValidPersonName(name) {
		return nil, errors.New("A person's name is 1 to 64 printable characters, as alice.")
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("%s needs one or more ids, as github:alice.", name)
	}
	list, own := ownList(doc, project)
	if list == nil {
		return nil, fmt.Errorf("could not update %s: the people key is not a list", file)
	}
	given := map[string]bool{}
	fresh := []string{}
	for _, id := range ids {
		if !box.ValidPersonID(id) {
			return nil, fmt.Errorf("%s is not a valid id. An id is SOURCE:HANDLE, as github:alice or slack:U024BE7LH.", id)
		}
		if box.GhostID(id) {
			return nil, errors.New(box.GhostRefused)
		}
		handle, account := box.PersonAccount(id)
		if given[strings.ToLower(handle)] {
			return nil, fmt.Errorf("%s is given twice.", handle)
		}
		given[strings.ToLower(handle)] = true
		replaced := false
		for _, p := range list {
			held := personIDs(p)
			for i, x := range held {
				s, _ := x.(string)
				old, fixed := box.PersonAccount(s)
				switch {
				case !strings.EqualFold(old, handle):
				case fixed != "" && account != "" && fixed != account:
					return nil, fmt.Errorf("%s is account %s now, and %s has it as account %s, so it may be another person. "+
						"To list the new account, remove %s first.", handle, account, listName(project), fixed, handle)
				case fixed == "" && account != "" && strings.EqualFold(personName(p), name):
					held[i], replaced = id, true
				default:
					return nil, fmt.Errorf("%s is already on %s. It belongs to %s.", handle, listName(project), personName(p))
				}
			}
		}
		if !replaced {
			fresh = append(fresh, id)
		}
	}
	added := &PersonAdded{Name: name, IDs: ids, Project: project}
	for _, p := range list {
		if strings.EqualFold(personName(p), name) {
			o := p.(*box.Object)
			o.Set("ids", append(personIDs(p), anyOf(fresh)...))
			added.Name, added.Linked = personName(p), true
			return added, nil
		}
	}
	person := box.NewObject()
	person.Set("name", name)
	person.Set("ids", anyOf(ids))
	holder.Set("people", append(list, person))
	if project != "" && !own {
		added.Note = NewListNote(project)
	}
	return added, nil
}

func anyOf(ids []string) []any {
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, id)
	}
	return out
}

// WithoutPerson takes nameOrID off the box's list (project "") or off project's own list: a name (without case) takes
// the person; an id (it holds ':') takes that id, and its person goes when no id is left. A list keeps its place when
// it is left empty: a project's empty list still replaces the box's, so nobody can act on its repositories.
func WithoutPerson(doc any, nameOrID, project, file string) (*PersonRemoved, error) {
	holder, err := listHolder(doc, project, file)
	if err != nil {
		return nil, err
	}
	list, own := ownList(doc, project)
	if list == nil {
		return nil, fmt.Errorf("could not update %s: the people key is not a list", file)
	}
	if !own {
		return nil, fmt.Errorf("%s has no list of its own. Run abox people list to see the lists.", project)
	}
	byID := strings.Contains(nameOrID, ":")
	wanted, _ := box.PersonAccount(nameOrID)
	removed := &PersonRemoved{Project: project}
	kept := []any{}
	for _, p := range list {
		if !byID {
			if strings.EqualFold(personName(p), nameOrID) {
				removed.Name = personName(p)
				continue
			}
			kept = append(kept, p)
			continue
		}
		ids := personIDs(p)
		left := slices.DeleteFunc(slices.Clone(ids), func(x any) bool {
			s, _ := x.(string)
			handle, _ := box.PersonAccount(s)
			return strings.EqualFold(handle, wanted)
		})
		if len(left) == len(ids) {
			kept = append(kept, p)
			continue
		}
		removed.Name, removed.ID = personName(p), nameOrID
		if len(left) == 0 {
			removed.Gone = true
			continue
		}
		p.(*box.Object).Set("ids", left)
		kept = append(kept, p)
	}
	if removed.Name == "" {
		what := "Nobody on " + listName(project) + " is called " + nameOrID
		if byID {
			what = nameOrID + " is not on " + listName(project)
		}
		return nil, fmt.Errorf("%s. Run abox people list to see the lists.", what)
	}
	holder.Set("people", kept)
	return removed, nil
}

// PreviewAddPerson checks the add against the admin's file and says what it writes; it writes nothing (the people.add
// operation does, planned).
func PreviewAddPerson(ctx context.Context, e *flow.Env, name string, ids []string, project string) (*PersonAdded, error) {
	p, err := e.BoxPaths(ctx, true)
	if err != nil {
		return nil, err
	}
	if ids, err = FixIDs(ctx, e.FS, p, ids); err != nil {
		return nil, err
	}
	var added *PersonAdded
	err = Preview(ctx, e, func(doc any, file string) (err error) {
		added, err = WithPerson(doc, name, ids, project, file)
		return err
	})
	return added, err
}

// PreviewRemovePerson checks the removal against the admin's file; it writes nothing (people.remove does, planned).
func PreviewRemovePerson(ctx context.Context, e *flow.Env, nameOrID, project string) (*PersonRemoved, error) {
	var removed *PersonRemoved
	err := Preview(ctx, e, func(doc any, file string) (err error) {
		removed, err = WithoutPerson(doc, nameOrID, project, file)
		return err
	})
	return removed, err
}
