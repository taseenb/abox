package diag

import (
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// checkPeople: a warning when nobody can start a run (the deployed configuration's people list is empty and no project
// has a list of its own with someone on it), and one for each person whose entry the repo host could fix to an account
// but is not. No line otherwise; the lists' structure is checkConfig's.
func (d *Doctor) checkPeople() {
	if !d.deployedInfo().exists {
		return
	}
	c := d.deployedConfig()
	if !c.AnyoneListed() {
		d.warn("people", "the people list is empty, so nobody can start a run. "+
			"Run sudo abox people add NAME github:LOGIN to add someone")
		return
	}
	h, err := sys.RepoHostOf(d.s.FS, d.p.Root)
	if err != nil {
		return // checkRepoHost says so
	}
	d.looseLogins(h.Provider, c.People, "")
	for _, p := range c.Projects {
		d.looseLogins(h.Provider, p.People, " --project "+render.ShellWord(p.Name))
	}
}

// looseLogins: the people of one list whose ids at source name no account.
func (d *Doctor) looseLogins(source string, people []box.Person, flag string) {
	for _, p := range people {
		var loose, words []string
		for _, id := range p.IDs {
			if _, account := box.PersonAccount(id); account == "" && strings.HasPrefix(id, source+":") {
				loose, words = append(loose, id), append(words, render.ShellWord(id))
			}
		}
		if len(loose) > 0 {
			d.warn("people", fmt.Sprintf("%s is on the people list by login only (%s), so another account that takes the login could start runs. "+
				"Run sudo abox people add %s %s%s to fix it to the account", p.Name, strings.Join(loose, ", "),
				render.ShellWord(p.Name), strings.Join(words, " "), flag))
		}
	}
}
