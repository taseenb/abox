package box

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A person on a people list: who may act on the box. The box's list is people[] in config.json; a
// project's own list (projects[].people) replaces it for the project's repositories. The runner's rules are the same
// (runner/src/config-people.ts). An id is <source>:<handle>, then #<account> when it is fixed to one account of the
// source, so that another account that takes the handle is refused.
type Person struct {
	Name string   `config:"name"`
	IDs  []string `config:"ids"`
}

// PersonAccount: a person's id without its account, and the account that it is fixed to ("" for none).
func PersonAccount(id string) (handle, account string) {
	handle, account, _ = strings.Cut(id, "#")
	return handle, account
}

var accountPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// ValidAccount: a source's own id of an account, as an id of the people list holds it.
func ValidAccount(account string) bool { return accountPattern.MatchString(account) }

// ValidPersonID: <source>:<handle>, a source of a-z, 0-9 and - (starting with a letter or digit), a handle of 1 to 100
// printable characters without spaces or #; then, when it is fixed, #<account>.
func ValidPersonID(id string) bool {
	id, account, fixed := strings.Cut(id, "#")
	if fixed && !ValidAccount(account) {
		return false
	}
	source, handle, ok := strings.Cut(id, ":")
	if !ok || source == "" || !(isLowerAlnum(rune(source[0]))) {
		return false
	}
	for _, r := range source {
		if !isLowerAlnum(r) && r != '-' {
			return false
		}
	}
	n := utf8.RuneCountInString(handle)
	return n >= 1 && n <= 100 && strings.IndexFunc(handle, func(r rune) bool { return !unicode.IsPrint(r) || r == ' ' }) < 0
}

// GhostID: the code host's name for a deleted account, and its source's for an edit's editor it cannot
// tell. Listed, it would admit them all, so no people list holds it (the runner leaves it out too).
func GhostID(id string) bool {
	handle, _ := PersonAccount(id)
	return strings.EqualFold(handle, ghost)
}

const ghost = "github:ghost"

// GhostRefused: why GhostID's id is refused.
const GhostRefused = ghost + " names a deleted account and cannot be listed."

func isLowerAlnum(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') }

// ValidPersonName: a person's name, 1 to 64 printable characters.
func ValidPersonName(name string) bool { return printableName(name) }

// printableName: 1 to 64 printable characters.
func printableName(name string) bool {
	n := utf8.RuneCountInString(name)
	return n >= 1 && n <= 64 && strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func peopleFrom(v any) []Person {
	list, _ := v.([]any)
	var out []Person
	for _, item := range list {
		if o, ok := item.(*Object); ok {
			out = append(out, Person{Name: str(field(o, "name")), IDs: stringsOf(field(o, "ids"))})
		}
	}
	return out
}

// people: the list at path (the box's people, or a project's projects[N].people); an id listed twice (without case) is
// refused.
func (v *validation) people(path string, x any) {
	list, ok := x.([]any)
	if !ok {
		v.add(path, "must be a list")
		return
	}
	seen := map[string]string{} // id, lower case, to where it was listed
	for i, item := range list {
		p := fmt.Sprintf("%s[%d]", path, i)
		o, ok := item.(*Object)
		if !ok {
			v.add(p, "must be an object")
			continue
		}
		if name, ok := field(o, "name").(string); !ok || !printableName(name) {
			v.add(p+".name", "must be 1 to 64 printable characters")
		}
		ids, ok := field(o, "ids").([]any)
		if !ok || len(ids) == 0 {
			v.add(p+".ids", "must be a list of one or more ids")
			continue
		}
		for j, x := range ids {
			at := fmt.Sprintf("%s.ids[%d]", p, j)
			id, ok := x.(string)
			if !ok || !ValidPersonID(id) {
				v.add(at, "must be <source>:<handle> (a source of a-z, 0-9 and -, a handle of 1 to 100 characters without spaces), and #<account> after it when it is fixed to one")
				continue
			}
			if GhostID(id) {
				v.add(at, strings.TrimSuffix(GhostRefused, "."))
				continue
			}
			handle, _ := PersonAccount(strings.ToLower(id))
			if first, dup := seen[handle]; dup {
				v.add(at, "repeats "+first)
				continue
			}
			seen[handle] = at
		}
	}
}

// boxPeople: the box's people list, when there is one.
func (v *validation) boxPeople(c *Object) {
	if has(c, "people") {
		v.people("people", field(c, "people"))
	}
}

// AnyoneListed: someone is on the box's people list or on a project's own (else nobody can start a run).
func (c *Config) AnyoneListed() bool {
	if len(c.People) > 0 {
		return true
	}
	for _, p := range c.Projects {
		if len(p.People) > 0 {
			return true
		}
	}
	return false
}
