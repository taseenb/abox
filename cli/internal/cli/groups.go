package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Heading is one section of the root help: Words, its top-level words in order (`abox help all` lists every command
// of each), and Common, those of them the root page shows.
type Heading struct {
	Name   string
	Words  []string
	Common []string
}

// Group is a group's text: Summary its row on the root page, About the paragraph its help opens with.
type Group struct {
	Summary string
	About   string
}

// HelpLayout is how help arranges a registry's commands: the headings, and each group's text by its words ("secret").
type HelpLayout struct {
	Headings []Heading
	Groups   map[string]Group
}

// SetHelp replaces the layout NewRegistry starts with (abox's).
func (r *Registry) SetHelp(l HelpLayout) { r.help = l }

// AddGroup gives a group its text, from the package that registers its commands: words names it ("secret", "web
// push"); a top-level word also takes its place last under heading, and on the root page when common.
func (r *Registry) AddGroup(heading, words string, common bool, g Group) {
	if r.help.Groups == nil {
		r.help.Groups = map[string]Group{}
	}
	r.help.Groups[words] = g
	if strings.Contains(words, " ") {
		return
	}
	for i := range r.help.Headings {
		if h := &r.help.Headings[i]; h.Name == heading {
			h.Words = append(h.Words, words)
			if common {
				h.Common = append(h.Common, words)
			}
		}
	}
}

// clone: a copy whose headings and groups are its own (a registry's AddGroup never reaches another's).
func (l HelpLayout) clone() HelpLayout {
	c := HelpLayout{Groups: maps.Clone(l.Groups)}
	for _, h := range l.Headings {
		c.Headings = append(c.Headings, Heading{Name: h.Name, Words: slices.Clone(h.Words), Common: slices.Clone(h.Common)})
	}
	return c
}

// GroupText is the text of the group named by its words joined by spaces.
func (r *Registry) GroupText(name string) Group { return r.help.Groups[name] }

// HelpGaps lists what the layout lacks for this registry: a visible top-level word under no heading or under two, a
// heading's word that names no visible command, a common word its heading does not hold, a group with no text.
func (r *Registry) HelpGaps() []string {
	var gaps []string
	visible := map[string]bool{}
	groups := map[string]bool{}
	for _, c := range append(slices.Clone(r.cmds), r.SessionVerbs()...) {
		if c.Hidden {
			continue
		}
		visible[c.Path[0]] = true
		for n := 1; n < len(c.Path); n++ {
			groups[strings.Join(c.Path[:n], " ")] = true
		}
	}
	placed := map[string]string{}
	for _, h := range r.help.Headings {
		for _, w := range h.Words {
			if other, twice := placed[w]; twice {
				gaps = append(gaps, fmt.Sprintf("%s is under %s and %s", w, other, h.Name))
			}
			placed[w] = h.Name
			if !visible[w] {
				gaps = append(gaps, fmt.Sprintf("%s (under %s) names no visible command", w, h.Name))
			}
		}
		for _, w := range h.Common {
			if !slices.Contains(h.Words, w) {
				gaps = append(gaps, fmt.Sprintf("%s is common under %s but not among its words", w, h.Name))
			}
		}
	}
	for _, c := range r.cmds {
		if w := c.Path[0]; visible[w] && placed[w] == "" {
			gaps = append(gaps, fmt.Sprintf("%s is under no heading", w))
			placed[w] = "-"
		}
	}
	for _, g := range sortedKeys(groups) {
		if t := r.help.Groups[g]; t.Summary == "" || t.About == "" {
			gaps = append(gaps, fmt.Sprintf("the group %s has no summary or no description", g))
		}
	}
	return gaps
}

func sortedKeys(m map[string]bool) []string {
	return slices.Sorted(maps.Keys(m))
}

// aboxHelp is abox's layout. A new top-level word or group needs its place here, or from its package (AddGroup):
// TestHelpCoversEveryCommand. The Box group's session words are the session verbs' (sessionWords).
var aboxHelp = HelpLayout{
	Headings: []Heading{
		{Name: "Box",
			Words: slices.Concat([]string{"install", "update", "upgrade", "status", "doctor"}, sessionWords(),
				[]string{"logs", "journal", "audit", "uninstall", "purge-retained"}),
			Common: append([]string{"install", "update", "status", "doctor"}, sessionWords()...)},
		{Name: "Runs",
			Words:  []string{"history", "tasks", "run", "stop", "retry", "steer", "pause", "resume", "standby"},
			Common: []string{"history", "standby"}},
		{Name: "Models",
			Words:  []string{"model", "provider", "harness", "probe"},
			Common: []string{"model", "provider", "harness"}},
		{Name: "Extensions",
			Words:  []string{"ext", "skills", "auth"},
			Common: []string{"ext", "skills"}},
		{Name: "Configuration",
			Words:  []string{"config", "repos", "project", "people", "secret", "prompts"},
			Common: []string{"config", "repos", "secret"}},
		{Name: "Data",
			Words:  []string{"backup", "restore", "export"},
			Common: []string{"backup", "restore"}},
		{Name: "Web",
			Words:  []string{"web", "docs"},
			Common: []string{"web"}},
		{Name: "Client",
			Words:  []string{"add", "list", "show", "remove", "purge", "default", "disconnect", "remember", "lock", "self", "version", "commands"},
			Common: []string{"add", "list"}},
	},
	Groups: map[string]Group{
		"auth": {Summary: "the extensions' credentials: see, seal and test them",
			About: "Extensions declare the credentials they need. abox seals them on the box and never shows them."},
		"config": {Summary: "the box's configuration: sync with ~/.abox, show, check, edit",
			About: "Your ~/.abox folder holds the box's configuration. abox config sync sends it to the box and brings " +
				"back changes made there."},
		"ext": {Summary: "the extensions: add, configure, update, remove, back up",
			About: "Extensions add what the box runs beside the agents: the harness, the repository host, Memory, " +
				"Docker, or your own."},
		"harness": {Summary: "the agents' harness: its default, its sign-in, your files for it",
			About: "The harness is the coding agent the box runs. Your files for it are in ~/.abox."},
		"model": {Summary: "each role's model: choose, show, set, list",
			About: "Each of the agents' roles runs on a model from the harness's catalog."},
		"probe": {Summary: "test a sealed provider key (abox runs it in a unit)",
			About: "abox runs abox probe llm itself. To test a key yourself, run abox provider test."},
		"people": {Summary: "the people lists: who can use /abox",
			About: "Only listed people can start a run. A project's own list replaces the box's for its repositories."},
		"project": {Summary: "groups repositories that the agents work on together",
			About: "A project groups configured repositories. An issue on any of them starts one task, with a draft PR in " +
				"each repository changed."},
		"prompts": {Summary: "the agents' prompts: show, edit, diff, reset to abox's default",
			About: "Your copies of the agents' prompts are in ~/.abox/prompts/."},
		"provider": {Summary: "the model providers and their API keys",
			About: "A model provider serves the models the harness uses. Its API key is sealed on the box."},
		"repos": {Summary: "the repositories the box serves: add, change, remove, check",
			About: "The box serves the configured repositories."},
		"secret": {Summary: "a repository's secrets and plain values",
			About: "Secrets are sealed on the box and sent only to the hosts you name. Plain values are not secret: " +
				"the agents can read them."},
		"self": {Summary: "this abox binary: its version, platform and path",
			About: "Shows the abox binary on this machine, not the box."},
		"skills": {Summary: "the agents' skills: add, remove, list, sync, export abox's own",
			About: "Skills are instructions the agents read, kept in the box's store. Yours are also in ~/.abox/skills/."},
		"tasks": {Summary: "the tasks: list, show, approve a plan",
			About: "A task is a thread's work."},
		"web": {Summary: "the box's web UI: open it, its service, its builds",
			About: "The web UI runs on the box, and you reach it through an SSH tunnel."},
	},
}
