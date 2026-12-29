package box

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The person's session folders under ~abox-dev/work: a repository's is OWNER__REPO; a project's is
// project.NAME, one folder per member (the slot's names, as the runner's membersOf gives them) and scratch/.

// SessionScratch is a project's folder for anything untracked.
const SessionScratch = "scratch"

// Member is a project's repository and its folder in the session.
type Member struct {
	Repo   Repo
	Folder string
}

// SessionUnit is a configured repository or project, as a session folder holds it: Folder is under the work folder,
// each member's folder under Folder (a repository's single member is the folder itself: Folder ""). Start is the member
// folder a session starts in when a project's member was named (one working copy), else "".
type SessionUnit struct {
	Name    string
	Project bool
	Folder  string
	Members []Member
	Start   string
}

// SessionUnitOf finds the unit name (a configured repository's slug, any case, or a project's name). A project's
// member gives its project's unit, started in the member's folder.
func (c *Config) SessionUnitOf(name string) (SessionUnit, bool) {
	if slug, ok := c.RepoSlug(name); ok {
		if p, ok := c.ProjectOf(slug); ok {
			u := c.projectUnit(p)
			for _, m := range u.Members {
				if strings.EqualFold(m.Repo.Slug, slug) {
					u.Start = m.Folder
					return u, true
				}
			}
		}
		for _, r := range c.Repos {
			if r.Slug == slug {
				return SessionUnit{Name: slug, Folder: LongFolder(slug), Members: []Member{{Repo: r}}}, true
			}
		}
	}
	if p, ok := c.ProjectNamed(name); ok {
		return c.projectUnit(p), true
	}
	return SessionUnit{}, false
}

func (c *Config) projectUnit(p Project) SessionUnit {
	return SessionUnit{Name: p.Name, Project: true, Folder: ProjectFolder(p.Name), Members: c.MembersOf(p)}
}

// ProjectFolder is a project's session folder under the work folder, project.NAME.
func ProjectFolder(name string) string { return "project." + name }

// SessionUnits names every configured repository and project, in the configuration's order.
func (c *Config) SessionUnits() []string {
	var out []string
	for _, r := range c.Repos {
		if r.Slug != "" {
			out = append(out, r.Slug)
		}
	}
	for _, p := range c.Projects {
		out = append(out, p.Name)
	}
	return out
}

// UnitRows are the units a person picks among: the projects, then the lone repositories (a project's member is its
// project's row, never one of its own).
func (c *Config) UnitRows() []SessionUnit {
	var projects, repos []SessionUnit
	for _, name := range c.SessionUnits() {
		u, ok := c.SessionUnitOf(name)
		switch {
		case !ok || u.Start != "":
		case u.Project:
			projects = append(projects, u)
		default:
			repos = append(repos, u)
		}
	}
	return append(projects, repos...)
}

// UnitNames are the units' names.
func UnitNames(units []SessionUnit) []string {
	names := make([]string, len(units))
	for i, u := range units {
		names[i] = u.Name
	}
	return names
}

// NeedsAUnit is the refusal of abox VERB run without a unit where nothing can ask, the box's units named.
func NeedsAUnit(verb string, names []string) string {
	if len(names) == 1 {
		return fmt.Sprintf("abox %s needs a repository or a project. Run abox %s %s.", verb, verb, names[0])
	}
	return fmt.Sprintf("abox %s needs a repository or a project, because the box has several: %s. Run abox %s NAME.",
		verb, strings.Join(names, ", "), verb)
}

// MembersOf is the runner's membersOf: each configured member's folder is its short name, or OWNER__REPO when another
// member shares the short name (any case) or the short name is scratch. Both read the cases of
// cli/testdata/member-folders.json.
func (c *Config) MembersOf(p Project) []Member {
	var repos []Repo
	for _, slug := range p.Repos {
		for _, r := range c.Repos {
			if strings.EqualFold(r.Slug, slug) {
				repos = append(repos, r)
				break
			}
		}
	}
	count := map[string]int{}
	for _, r := range repos {
		count[shortKey(r.Slug)]++
	}
	out := make([]Member, 0, len(repos))
	for _, r := range repos {
		folder := shortName(r.Slug)
		if count[shortKey(r.Slug)] > 1 || shortKey(r.Slug) == SessionScratch {
			folder = LongFolder(r.Slug)
		}
		out = append(out, Member{Repo: r, Folder: folder})
	}
	return out
}

// LongFolder is OWNER__REPO.
func LongFolder(slug string) string { return strings.Replace(slug, "/", "__", 1) }

func shortName(slug string) string { return slug[strings.Index(slug, "/")+1:] }

func shortKey(slug string) string { return strings.ToLower(shortName(slug)) }

// SlotMax: a repository's and a project's slots are 0 to SlotMax (the runner's SLOT_MAX).
const SlotMax = 3

// ProjectSlotFolder is a project's slot k in the agents' workspace, project.NAME@k.
func ProjectSlotFolder(name string, k int) string { return ProjectFolder(name) + "@" + strconv.Itoa(k) }

// MemberProjects: the projects with an enabled member, in the configuration's order (their runs leave a disabled
// member out).
func (c *Config) MemberProjects() []Project {
	var out []Project
	for _, p := range c.Projects {
		if slices.ContainsFunc(c.MembersOf(p), func(m Member) bool { return m.Repo.Enabled() }) {
			out = append(out, p)
		}
	}
	return out
}

// ProjectTree: a folder a project's runs work in and the name its bank takes: ProjectBank for a slot's root, the
// member's clone folder (OWNER__REPO) for a member's folder, so a member keeps its repository's bank.
type ProjectTree struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// ProjectTrees: for each of MemberProjects, each slot's root under workspace (on ProjectBank) and each enabled
// member's folder in it; a disabled member's folder gets none, as its runs leave it out.
func (c *Config) ProjectTrees(workspace string, renames []ProjectRename) []ProjectTree {
	var out []ProjectTree
	for _, p := range c.MemberProjects() {
		members := slices.DeleteFunc(c.MembersOf(p), func(m Member) bool { return !m.Repo.Enabled() })
		bank := c.ProjectBank(renames, p.Name)
		for k := 0; k <= SlotMax; k++ {
			root := workspace + "/" + ProjectSlotFolder(p.Name, k)
			out = append(out, ProjectTree{Path: root, Name: bank})
			for _, m := range members {
				out = append(out, ProjectTree{Path: root + "/" + m.Folder, Name: LongFolder(m.Repo.Slug)})
			}
		}
	}
	return out
}
