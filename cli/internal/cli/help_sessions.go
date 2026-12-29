package cli

import (
	"fmt"
	"maps"
	"slices"

	"github.com/taseenb/abox/cli/internal/box"
)

// harnessName: a release alias's harness as the help names it (the client's release table's Name).
func harnessName(word string) string {
	if n := box.ReleaseHarnesses[word].Name; n != "" {
		return n
	}
	return word
}

// sessionWords: the session verbs' words (the release's aliases, sorted), as the root help's Box group places them.
func sessionWords() []string { return slices.Sorted(maps.Keys(box.ReleaseAliases)) }

// SessionVerbs: `abox WORD [OWNER/REPO|PROJECT]` for each release harness's alias, when this registry opens sessions (SessionPath).
// The alias is no registered command (aliasForm resolves it), so the help and the site's reference list it from here.
func (r *Registry) SessionVerbs() []*Command {
	open, used := r.lookup(SessionPath)
	if open == nil || used != len(SessionPath) {
		return nil
	}
	var out []*Command
	for _, word := range sessionWords() {
		out = append(out, &Command{Spec: Spec{
			Path:    []string{word},
			Args:    "[OWNER/REPO|PROJECT]",
			Summary: fmt.Sprintf("open the box's %s in a repository or a project", harnessName(word)),
			Where:   open.Where,
			Needs:   open.Needs,
		}})
	}
	return out
}

// sessionAbout: what `abox WORD [OWNER/REPO|PROJECT]` does (its help's first paragraph): it names the alias's harness,
// which need not be the box's default.
func sessionAbout(word string) string {
	name := harnessName(word)
	return fmt.Sprintf("Opens %s (the %s harness) in a session folder of a repository or a project. "+
		"%s runs on the box under your own account, so it can commit and push through the gateway. "+
		"With no repository or project named, abox lists them to choose from. "+
		"Flags go to the harness as they are. "+
		"Run abox %s acme/web -c to continue the last conversation in acme/web. "+
		"Run abox push --pr in the session's folder, or abox push OWNER/REPO|PROJECT --pr on your computer, "+
		"to push the work and open draft changes.", name, box.ReleaseAliases[word], name, word)
}

// sessionVerb: the session verb shown as word, else nil.
func (r *Registry) sessionVerb(word string) *Command {
	for _, c := range r.SessionVerbs() {
		if c.Path[0] == word {
			return c
		}
	}
	return nil
}
