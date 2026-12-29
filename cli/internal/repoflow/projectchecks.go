package repoflow

import (
	"fmt"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// A project edit's refusals in plain words, checked before the edit so `abox project` and the projects.* operations
// say the same sentence: what failed, why, and the one command that fixes it. box.CheckConfig still runs after them
// (WriteAdmin, the operations' plan): it refuses what these let through.

// ProjectRefusal: an edit refused before it was made, in the words a person reads. The operations return it as a
// refusal.
type ProjectRefusal struct{ Msg string }

func (r *ProjectRefusal) Error() string { return r.Msg }

func refuse(format string, args ...any) error {
	return &ProjectRefusal{Msg: fmt.Sprintf(format, args...)}
}

// CheckHarness: a repository's or project's harness (an id; "" puts it back to the default, always allowed) is one of
// the release's harnesses the configuration holds under extensions, else the edit is refused naming its ext add.
func CheckHarness(c *box.Config, id *string) error {
	switch {
	case id == nil || *id == "":
		return nil
	case !box.IsHarness(*id):
		return refuse("%s is not a harness (%s).", *id, strings.Join(box.HarnessIDs(), " or "))
	case !slices.ContainsFunc(c.Extensions, func(e box.Named[any]) bool { return e.ID == *id }):
		return refuse("%s is not installed. Run sudo abox ext add %s first.", *id, *id)
	}
	return nil
}

// HarnessFlag: --harness's word: an empty one goes back to the default, else a harness's id or alias, its id returned.
func HarnessFlag(word string) (string, error) {
	if word == "" {
		return "", nil
	}
	if id, ok := box.HarnessWord(word); ok {
		return id, nil
	}
	return "", fmt.Errorf("--harness takes a harness's id or alias (%s; abox ext list), or '' for none of its own",
		strings.Join(box.HarnessIDs(), ", "))
}

// Move: a repository an edit takes out of one project and into another.
type Move struct {
	Repo string `json:"repo"`
	From string `json:"from"`
	To   string `json:"to"`
}

func (m Move) String() string {
	return fmt.Sprintf("moves %s from %s to %s", m.Repo, m.From, m.To)
}

// checkNewProject: a new project's name and members, each member as repos[] writes it. A name the renames file shows
// renamed away is not taken again (its bank and folders are the project it became), except by self, the
// project going back to a name it had.
func checkNewProject(c *box.Config, p NewProject, self string) error {
	switch why := box.ProjectReservedWords[p.Name]; {
	case !box.ValidProjectName(p.Name):
		return refuse("%s is not a valid project name. Use 2 to 32 lowercase letters, digits and hyphens, starting with a letter.", p.Name)
	case why == box.ProjectCommandWord, why == box.ProjectAliasVerb: // an alias verb is a word of the session commands
		return refuse("%s is an abox command, so it cannot name a project. Choose another name.", p.Name)
	case p.Words[p.Name] != "":
		return refuse("%s is the command word of the extension %s (abox %s), so it cannot name a project. Choose another name; abox ext words lists the words.", p.Name, p.Words[p.Name], p.Name)
	case hasProject(c, p.Name):
		return refuse("A project named %s already exists. Run abox project set %s to change it.", p.Name, p.Name)
	}
	if to := box.RenamedTo(p.Renames, p.Name); to != "" && !strings.EqualFold(to, self) {
		return refuse("%s was renamed to %s. Choose another name.", p.Name, to)
	}
	for _, s := range p.Repos {
		if err := configured(c, s); err != nil {
			return err
		}
		if other, in := c.ProjectOf(s); in {
			return refuse("%s is in the project %s. Run abox project set %s --remove %s first.", s, other.Name, other.Name, s)
		}
	}
	return nil
}

// checkSet: the members project's edit adds and removes; the moves it makes when f.Move lets a member of another
// project come here. A move that would leave that project with no repository is refused, as is a removal that would
// leave this one with none.
func checkSet(c *box.Config, project box.Project, f box.ProjectFields) ([]Move, error) {
	var moves []Move
	leaving := map[string][]string{} // another project's name to its members this edit takes
	for _, s := range f.Add {
		if err := configured(c, s); err != nil {
			return nil, err
		}
		other, in := c.ProjectOf(s)
		if !in || other.Name == project.Name {
			continue
		}
		if !f.Move {
			return nil, refuse("%s is in the project %s. Run abox project set %s --add %s --yes to move it.", s, other.Name, project.Name, s)
		}
		moves = append(moves, Move{Repo: s, From: other.Name, To: project.Name})
		leaving[other.Name] = append(leaving[other.Name], s)
	}
	for _, m := range moves {
		other, _ := c.ProjectNamed(m.From)
		if taken := leaving[m.From]; len(kept(other.Repos, taken)) == 0 {
			return nil, refuse("%s of %s. Run abox project remove %s first.", onlyRepos(taken), m.From, m.From)
		}
	}
	if len(f.Remove) > 0 && len(kept(append(append([]string{}, project.Repos...), f.Add...), f.Remove)) == 0 {
		return nil, refuse("%s of %s. Run abox project remove %s to remove the project.", onlyRepos(project.Repos), project.Name, project.Name)
	}
	return moves, nil
}

func hasProject(c *box.Config, name string) bool {
	_, ok := c.ProjectNamed(name)
	return ok
}

func configured(c *box.Config, s string) error {
	if _, ok := c.RepoSlug(s); !ok {
		return refuse("%s is not a configured repository. Run abox repos add %s first.", s, s)
	}
	return nil
}

// kept: members not in gone (any case).
func kept(members, gone []string) []string {
	var out []string
	for _, m := range members {
		in := false
		for _, g := range gone {
			in = in || strings.EqualFold(m, g)
		}
		if !in {
			out = append(out, m)
		}
	}
	return out
}

// onlyRepos: "a/b is the only repository" or "a/b and c/d are the only repositories".
func onlyRepos(slugs []string) string {
	if len(slugs) == 1 {
		return slugs[0] + " is the only repository"
	}
	return strings.Join(slugs, " and ") + " are the only repositories"
}

// setNames: the fields f changes, as the flow's answer says them, a move named as one.
func setNames(f box.ProjectFields, moves []Move) []string {
	var names []string
	for _, m := range moves {
		names = append(names, fmt.Sprintf("moved %s from %s", m.Repo, m.From))
	}
	rest := f
	rest.Add = nil
	for _, s := range f.Add {
		moved := false
		for _, m := range moves {
			moved = moved || strings.EqualFold(m.Repo, s)
		}
		if !moved {
			rest.Add = append(rest.Add, s)
		}
	}
	return append(names, box.ProjectFieldNames(rest)...)
}
