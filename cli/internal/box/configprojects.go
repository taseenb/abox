package box

import (
	"fmt"
	"strings"
)

// A project: repositories worked on together (projects[] in config.json). Validate holds the rules; a
// repository is in at most one project.
type Project struct {
	Name            string   `config:"name"`
	Repos           []string `config:"repos"`
	MaxParallelRuns Number   `config:"max_parallel_runs"`
	timeoutMin      Number   `config:"timeout_min"`
	// Harness: the harness its runs start on when neither the task nor the member's repository names one ("" the default).
	Harness string `config:"harness"`
	// People: its own people list, which replaces the box's for its repositories (nil: the box's applies).
	People []Person `config:"people"`
	// HandoffTokens: the lead's context at which it hands off, for the project's tasks (agentd's).
	HandoffTokens Number `config:"handoff_tokens"`
	// planFirst: a bare command on the project's tasks plans first (agentd's); it wins over the repository's.
	planFirst *bool `config:"plan_first"`
	// membersTimeout: the largest of its members' time limits (each member's own, else the default), ConfigFrom's.
	membersTimeout Number
}

// DefaultTimeoutMin: a repository's time limit in minutes when it has none of its own (the runner's too).
const DefaultTimeoutMin = 60

// OwnTimeoutMin: the project's own time limit in minutes as written, "" when it has none.
func (p Project) OwnTimeoutMin() Number { return p.timeoutMin }

// PlanFirst: the project's plan_first as written, nil when absent (when set, it wins over its members').
func (p Project) PlanFirst() *bool { return p.planFirst }

// TimeoutMin: the project's own time limit, else the largest of its members' (as ConfigFrom read them).
func (p Project) TimeoutMin() Number {
	if p.timeoutMin != "" {
		return p.timeoutMin
	}
	return p.membersTimeout
}

// ProjectOf: the project repository slug (any case) is in.
func (c *Config) ProjectOf(slug string) (Project, bool) {
	for _, p := range c.Projects {
		for _, m := range p.Repos {
			if strings.EqualFold(m, slug) {
				return p, true
			}
		}
	}
	return Project{}, false
}

// ProjectNamed: the project called name.
func (c *Config) ProjectNamed(name string) (Project, bool) {
	for _, p := range c.Projects {
		if p.Name == name {
			return p, true
		}
	}
	return Project{}, false
}

// RepoSlug: the configured slug that matches slug ignoring case, as repos[] writes it.
func (c *Config) RepoSlug(slug string) (string, bool) {
	for _, r := range c.Repos {
		if r.Slug != "" && strings.EqualFold(r.Slug, slug) {
			return r.Slug, true
		}
	}
	return "", false
}

func projectsFrom(v any, repos []Repo) []Project {
	list, _ := v.([]any)
	var out []Project
	for _, item := range list {
		o, ok := item.(*Object)
		if !ok {
			continue
		}
		p := Project{Name: str(field(o, "name")), Repos: stringsOf(field(o, "repos")),
			MaxParallelRuns: numberOf(field(o, "max_parallel_runs")), timeoutMin: numberOf(field(o, "timeout_min")),
			Harness: str(field(o, "harness")), People: peopleFrom(field(o, "people")),
			HandoffTokens: numberOf(field(o, "handoff_tokens")), planFirst: boolPtr(field(o, "plan_first"))}
		best := -1.0
		for _, r := range repos {
			if !hasFold(p.Repos, r.Slug) {
				continue
			}
			n := r.TimeoutMin()
			if _, ok := n.Float(); !ok {
				n = Number(fmt.Sprint(DefaultTimeoutMin))
			}
			if f, _ := n.Float(); f > best {
				best, p.membersTimeout = f, n
			}
		}
		out = append(out, p)
	}
	return out
}

func hasFold(list []string, s string) bool {
	for _, x := range list {
		if s != "" && strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func (v *validation) projects(c *Object) {
	if !has(c, "projects") {
		return
	}
	list, ok := field(c, "projects").([]any)
	if !ok {
		v.add("projects", "must be a list")
		return
	}
	slugs := map[string]string{} // configured slug, lower case, to the slug as written
	if repos, ok := field(c, "repos").([]any); ok {
		for _, r := range repos {
			if s, ok := field(r, "slug").(string); ok && ValidRepoSlug(s) && slugs[strings.ToLower(s)] == "" {
				slugs[strings.ToLower(s)] = s
			}
		}
	}
	names := map[string]string{}  // name to where it was listed
	member := map[string]string{} // member, lower case, to its project's path and name
	for i, item := range list {
		p := fmt.Sprintf("projects[%d]", i)
		o, ok := item.(*Object)
		if !ok {
			v.add(p, "must be an object")
			continue
		}
		name, _ := field(o, "name").(string)
		v.projectName(p, name, names)
		v.projectRepos(p, name, field(o, "repos"), slugs, member)
		if has(o, "max_parallel_runs") {
			if _, ok := RepoParallelRuns(field(o, "max_parallel_runs")); !ok {
				v.add(p+".max_parallel_runs", fmt.Sprintf("must be a whole number from 1 to %d", MaxRepoSlots))
			}
		}
		if has(o, "timeout_min") {
			if f, ok := number(field(o, "timeout_min")); !ok || f <= 0 {
				v.add(p+".timeout_min", "must be a positive number")
			}
		}
		v.handoffTokens(o, p)
		if _, ok := present(o, "plan_first", false).(bool); !ok {
			v.add(p+".plan_first", "must be a boolean")
		}
		v.namedHarness(c, o, p)
		if has(o, "people") {
			v.people(p+".people", field(o, "people"))
		}
	}
}

// ValidProjectName: 2 to 32 of a-z, 0-9 and -, starting with a letter (a reserved word is valid here).
func ValidProjectName(name string) bool {
	return extensionID.MatchString(name)
}

func (v *validation) projectName(p, name string, names map[string]string) {
	path := p + ".name"
	if !ValidProjectName(name) {
		v.add(path, "must be 2 to 32 of a-z, 0-9 and -, starting with a letter")
		return
	}
	if why, ok := ProjectReservedWords[name]; ok {
		v.add(path, why)
		return
	}
	if first, dup := names[name]; dup {
		v.add(path, "repeats "+first)
		return
	}
	names[name] = p
}

func (v *validation) projectRepos(p, name string, x any, slugs, member map[string]string) {
	list, ok := x.([]any)
	if !ok || len(list) == 0 {
		v.add(p+".repos", "must be a list of one or more repositories")
		return
	}
	mine := map[string]string{}
	for j, m := range list {
		path := fmt.Sprintf("%s.repos[%d]", p, j)
		s, ok := m.(string)
		key := strings.ToLower(s)
		switch {
		case !ok:
			v.add(path, "must be a repository (owner/repo)")
		case slugs[key] == "":
			v.add(path, "is not in repos")
		case mine[key] != "":
			v.add(path, "repeats "+mine[key])
		case member[key] != "":
			v.add(path, "is already in "+member[key])
		default:
			mine[key] = path
		}
	}
	for k := range mine {
		member[k] = p + " (" + name + ")"
	}
}

// projectEntry: a new project's entry, keys in the order the docs show.
func projectEntry(name string, repos []string, maxParallel, timeout int) *Object {
	o := NewObject()
	o.Set("name", name)
	members := make([]any, 0, len(repos))
	for _, r := range repos {
		members = append(members, r)
	}
	o.Set("repos", members)
	if maxParallel != 0 {
		o.Set("max_parallel_runs", maxParallel)
	}
	if timeout != 0 {
		o.Set("timeout_min", timeout)
	}
	return o
}
