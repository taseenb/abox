package box

import "strings"

// The projects' edits (projects[]), as the repositories' are: ok is false when projects is there and not a list.

// ProjectFields: what `abox project set` changes. Members are added at the end and removed (any case), keeping the
// order and never repeating one; a field's 0 removes the project's own value. Move lets an added member of another
// project leave it (repoflow takes it out of that project in the same edit). Harness: its runs' harness by its id, ""
// removes it (the default).
type ProjectFields struct {
	Add, Remove                 []string
	MaxParallelRuns, TimeoutMin *int
	Harness                     *string
	Move                        bool
}

// projects is the projects list; absent and null read as empty.
func (d *ConfigDoc) projects() (list []any, ok bool) {
	if d.root == nil {
		return nil, false
	}
	list, ok = orDefault(field(d.Doc(), "projects"), []any{}).([]any)
	return list, ok
}

// AddProject appends the project {name, repos, max_parallel_runs?, timeout_min?} (a field's 0 leaves it out).
func (d *ConfigDoc) AddProject(name string, repos []string, maxParallelRuns, timeoutMin int) bool {
	list, ok := d.projects()
	if !ok {
		return false
	}
	d.root.Set("projects", append(list, projectEntry(name, repos, maxParallelRuns, timeoutMin)))
	return true
}

// DropProject drops the project called name; the last one gone takes the projects key with it, so a configuration
// without projects equals a fresh one.
func (d *ConfigDoc) DropProject(name string) (found, ok bool) {
	list, ok := d.projects()
	if !ok {
		return false, false
	}
	kept := []any{}
	for _, p := range list {
		if n, _ := field(p, "name").(string); n == name {
			found = true
			continue
		}
		kept = append(kept, p)
	}
	switch {
	case !found:
	case len(kept) == 0:
		d.root.Delete("projects")
	default:
		d.root.Set("projects", kept)
	}
	return found, true
}

// RenameProject gives the project called name the name next, keeping its place and every other key.
func (d *ConfigDoc) RenameProject(name, next string) (found, ok bool) {
	list, ok := d.projects()
	if !ok {
		return false, false
	}
	for _, item := range list {
		entry, isEntry := item.(*Object)
		if n, _ := field(entry, "name").(string); isEntry && n == name {
			entry.Set("name", next)
			return true, true
		}
	}
	return false, true
}

// SetProject changes the project called name in place, keeping its place and every key not told to change.
func (d *ConfigDoc) SetProject(name string, f ProjectFields) (found, ok bool) {
	list, ok := d.projects()
	if !ok {
		return false, false
	}
	for _, item := range list {
		entry, isEntry := item.(*Object)
		if n, _ := field(entry, "name").(string); !isEntry || n != name {
			continue
		}
		setProjectFields(entry, f)
		return true, true
	}
	return false, true
}

func setProjectFields(entry *Object, f ProjectFields) {
	if len(f.Add) > 0 || len(f.Remove) > 0 {
		members := []any{}
		var seen []string
		keep := func(s string) {
			if !hasFold(seen, s) && !hasFold(f.Remove, s) {
				seen = append(seen, s)
				members = append(members, s)
			}
		}
		list, _ := field(entry, "repos").([]any)
		for _, m := range list {
			if s, ok := m.(string); ok {
				keep(s)
			} else {
				members = append(members, m)
			}
		}
		for _, s := range f.Add {
			keep(s)
		}
		entry.Set("repos", members)
	}
	for _, x := range []struct {
		key string
		n   *int
	}{{"max_parallel_runs", f.MaxParallelRuns}, {"timeout_min", f.TimeoutMin}} {
		switch {
		case x.n == nil:
		case *x.n == 0:
			entry.Delete(x.key)
		default:
			entry.Set(x.key, *x.n)
		}
	}
	setHarness(entry, f.Harness)
}

// ProjectFieldNames: the fields f changes, for the flow's answer.
func ProjectFieldNames(f ProjectFields) []string {
	var out []string
	if len(f.Add) > 0 {
		out = append(out, "added "+strings.Join(f.Add, ", "))
	}
	if len(f.Remove) > 0 {
		out = append(out, "removed "+strings.Join(f.Remove, ", "))
	}
	if f.MaxParallelRuns != nil {
		out = append(out, "max_parallel_runs")
	}
	if f.TimeoutMin != nil {
		out = append(out, "timeout_min")
	}
	if f.Harness != nil {
		out = append(out, "harness")
	}
	return out
}
