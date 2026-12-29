package box

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/secret"
)

// An extension's skills, checked with its manifest: a harness-safe name, the front matter's name and description, no
// credential, only plain files and directories. A refusal names the file and line, never a matched value.

// refusedKeys: front matter keys a skill never sets: nobody's piece widens what the agents may do.
var (
	refusedKeys = map[string]string{
		"permission":    "the managed permissions apply to every agent: a piece cannot change them",
		"permissions":   "the managed permissions apply to every agent: a piece cannot change them",
		"tools":         "the managed permissions apply to every agent: a piece cannot change them",
		"allowed-tools": "the managed permissions apply to every agent: a piece cannot change them",
		"request":       "headers to the provider are refused until abox decides how tokens reach them",
	}
)

// CheckSkill checks an extension's skills' entries; scan: the secret scan (abox's own skip it: the gate scans them).
func CheckSkill(entries []TreeEntry, scan bool) []string {
	c := &skillCheck{skills: map[string]bool{}, noScan: !scan}
	if len(entries) > AdminEntriesLimit {
		c.add("", fmt.Sprintf("more than %d files and directories", AdminEntriesLimit))
		return c.problems
	}
	total := 0
	for _, e := range entries {
		switch e.Kind {
		case EntryDir:
			c.dir(e.Path)
		case EntryFile:
			total += len(e.Data)
			c.file(e)
		default:
			c.add(e.Path, "only plain files and directories are allowed. A link, a device or a second name of a file is refused")
		}
	}
	if total > AdminTotalLimit {
		c.add("", fmt.Sprintf("larger than %d MiB in all", AdminTotalLimit>>20))
	}
	for _, name := range sortedKeys(c.skills) {
		if !c.skills[name] {
			c.add("skills/"+name, "a skill needs its SKILL.md")
		}
	}
	return c.problems
}

type skillCheck struct {
	problems []string
	skills   map[string]bool
	noScan   bool
}

func (c *skillCheck) add(p, message string) {
	c.problems = append(c.problems, path.Join("", p)+": "+message)
}

func (c *skillCheck) addLine(p string, line int, message string) {
	c.add(p, fmt.Sprintf("line %d: %s", line, message))
}

func (c *skillCheck) name(p, name string) bool {
	switch {
	case !PieceName.MatchString(name):
		c.add(p, fmt.Sprintf("%q is not a skill name. A name has lowercase letters, digits and dashes, 64 at most, and starts with a letter or a digit", name))
		return false
	case !SkillName.MatchString(name) || len(name) > SkillNameMax:
		c.add(p, fmt.Sprintf("%q is not a skill name: words of lowercase letters and digits joined by single dashes, %d at most (the harnesses' rule)", name, SkillNameMax))
		return false
	}
	return true
}

func (c *skillCheck) dir(p string) {
	parts := strings.Split(p, "/")
	switch {
	case p == "skills", parts[0] == "skills" && len(parts) > 2:
	case parts[0] == "skills" && len(parts) == 2:
		if c.name(p, parts[1]) {
			if _, seen := c.skills[parts[1]]; !seen {
				c.skills[parts[1]] = false
			}
		}
	default:
		c.add(p, "not part of the layout: skills/NAME/SKILL.md")
	}
}

func (c *skillCheck) file(e TreeEntry) {
	p := e.Path
	if !c.noScan {
		if line := secret.SecretLine(string(e.Data)); line > 0 {
			c.addLine(p, line, "looks like a credential: keep secrets out of these files")
			return
		}
	}
	parts := strings.Split(p, "/")
	switch {
	case parts[0] == "skills" && len(parts) == 3 && parts[2] == "SKILL.md":
		if c.name(p, parts[1]) {
			c.skills[parts[1]] = true
			c.skill(p, parts[1], e.Data)
		}
	case parts[0] == "skills" && len(parts) >= 3:
		if _, seen := c.skills[parts[1]]; !seen && PieceName.MatchString(parts[1]) {
			c.skills[parts[1]] = false
		}
	default:
		c.add(p, "not part of the layout: skills/NAME/SKILL.md")
	}
}

func (c *skillCheck) skill(p, dir string, data []byte) {
	keys := c.frontMatter(p, data, nil, map[string]bool{"name": true, "description": true})
	if keys == nil {
		return
	}
	if name := keys["name"]; name.value != dir {
		c.addLine(p, name.line, fmt.Sprintf("name must be %s, the skill's directory", dir))
	}
	if d := keys["description"]; utf8.RuneCountInString(d.value) > SkillDescriptionMax {
		c.addLine(p, d.line, fmt.Sprintf("description is longer than %d characters (the harnesses' limit)", SkillDescriptionMax))
	}
}

type fmKey struct {
	value string
	line  int
}

var fmKeyLine = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*):(.*)$`)

func (c *skillCheck) frontMatter(p string, data []byte, allowed []string, required map[string]bool) map[string]fmKey {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], " \t") != "---" {
		c.addLine(p, 1, "front matter must open with --- on the first line")
		return nil
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(lines[i], " \t") == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		c.addLine(p, 1, "front matter is not closed with ---")
		return nil
	}
	keys := map[string]fmKey{}
	seenKey := false
	for i := 1; i < end; i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// only plain `key: value` lines and their continuations: YAML's other key spellings could smuggle a refused key
		if line[0] == ' ' || line[0] == '\t' {
			if !seenKey {
				c.addLine(p, i+1, "front matter must start with a key at the start of a line")
			}
			continue
		}
		m := fmKeyLine.FindStringSubmatch(line)
		if m == nil || (m[2] != "" && m[2][0] != ' ' && m[2][0] != '\t') {
			c.addLine(p, i+1, "not a plain key: value line (quoted keys, flow mappings and other YAML forms are refused here)")
			continue
		}
		seenKey = true
		key, value := m[1], strings.Trim(strings.TrimSpace(m[2]), `"'`)
		keys[key] = fmKey{value: value, line: i + 1}
		if why, refused := refusedKeys[key]; refused {
			c.addLine(p, i+1, key+" is refused: "+why)
			continue
		}
		if allowed != nil && !slices.Contains(allowed, key) {
			c.addLine(p, i+1, fmt.Sprintf("%s is not a skill setting here (allowed: %s)", key, strings.Join(allowed, ", ")))
		}
	}
	for _, key := range sortedKeys(required) {
		if keys[key].value == "" {
			c.addLine(p, 1, "front matter needs "+key)
		}
	}
	return keys
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}
