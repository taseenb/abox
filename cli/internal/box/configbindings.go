package box

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A binding: a source's channel linked to a target, a repository or a project, for the signals that name
// no target of their own (a chat's). bindings[] in config.json; a channel is bound once per source. The target need
// not be on the box: a signal for one it does not have is refused as an unconfigured repository's. The runner's rules
// are the same (runner/src/config-bindings.ts).
type Binding struct {
	Source  string `config:"source"`
	Channel string `config:"channel"`
	Repo    string `config:"repo"`
	Project string `config:"project"`
}

// sourceName: a source's id as a person id names it (ValidPersonID's source): a-z, 0-9 and -, from a letter or digit.
var sourceName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// ValidChannel: 1 to 200 printable characters.
func ValidChannel(channel string) bool {
	n := utf8.RuneCountInString(channel)
	return n >= 1 && n <= 200 && strings.IndexFunc(channel, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func bindingsFrom(v any) []Binding {
	list, _ := v.([]any)
	var out []Binding
	for _, item := range list {
		if o, ok := item.(*Object); ok {
			out = append(out, Binding{Source: str(field(o, "source")), Channel: str(field(o, "channel")),
				Repo: str(field(o, "repo")), Project: str(field(o, "project"))})
		}
	}
	return out
}

// bindings: each entry a source, a channel and exactly one of repo and project; a source's channel bound twice is
// refused.
func (v *validation) bindings(c *Object) {
	if !has(c, "bindings") {
		return
	}
	list, ok := field(c, "bindings").([]any)
	if !ok {
		v.add("bindings", "must be a list")
		return
	}
	seen := map[string]string{} // source and channel to where they were bound
	for i, item := range list {
		p := fmt.Sprintf("bindings[%d]", i)
		o, ok := item.(*Object)
		if !ok {
			v.add(p, "must be an object")
			continue
		}
		source, sourceOK := field(o, "source").(string)
		if !sourceOK || !sourceName.MatchString(source) {
			v.add(p+".source", "must be a source's id (a-z, 0-9 and -)")
		}
		channel, channelOK := field(o, "channel").(string)
		if !channelOK || !ValidChannel(channel) {
			v.add(p+".channel", "must be 1 to 200 printable characters")
		} else if sourceOK {
			key := source + "\n" + channel
			if first, dup := seen[key]; dup {
				v.add(p+".channel", "repeats "+first)
			} else {
				seen[key] = p + ".channel"
			}
		}
		v.bindingTarget(p, o)
	}
}

// bindingTarget: exactly one of repo (a slug) and project (a project's name).
func (v *validation) bindingTarget(p string, o *Object) {
	switch hasRepo, hasProject := has(o, "repo"), has(o, "project"); {
	case hasRepo == hasProject:
		v.add(p, "must name a repo or a project (one of them)")
	case hasRepo:
		if s, ok := field(o, "repo").(string); !ok || !ValidRepoSlug(s) {
			v.add(p+".repo", "must be a repository (owner/repo)")
		}
	default:
		if s, ok := field(o, "project").(string); !ok || !ValidProjectName(s) {
			v.add(p+".project", "must be 2 to 32 of a-z, 0-9 and -, starting with a letter")
		}
	}
}
