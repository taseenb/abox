// Package skills is the box's skills store: the skills every harness's agents read, one folder per skill in
// AGENT_HOME/.agents/skills/, root's and never the agents' to write, with root's manifest beside the box's state. A
// skill is checked on the client before it is sent and again by root before it is written.
package skills

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/sys"
)

// NameRule: a skill's (and its folder's) name.
var NameRule = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

const (
	MaxBytes       = 1 << 20 // all the skill's files together
	MaxFiles       = 200
	MaxDescription = 1024
	Entry          = "SKILL.md"
)

// Skill: its name and files by slash path below its folder. Modes are never kept: the store writes every file 0644.
type Skill struct {
	Name        string
	Description string
	Files       map[string][]byte
}

// CheckNames: the name rule, and every file a path inside the skill's folder. A list of files from elsewhere passes it
// before a name is joined to a folder.
func CheckNames(name string, files iter.Seq[string]) error {
	if !NameRule.MatchString(name) {
		return fmt.Errorf("%q is not a valid skill name. Use at most 64 lowercase letters, digits and dashes, and start with a letter or digit", name)
	}
	for _, rel := range slices.Sorted(files) {
		if problem := pathProblem(rel); problem != "" {
			return fmt.Errorf("skill %s: %s", name, problem)
		}
	}
	return nil
}

// Check: the name rule, SKILL.md's name and description, MaxFiles, MaxBytes, paths inside; sets the description.
func Check(sk *Skill) error {
	if err := CheckNames(sk.Name, maps.Keys(sk.Files)); err != nil {
		return err
	}
	if len(sk.Files) > MaxFiles {
		return fmt.Errorf("skill %s has %d files, more than the limit of %d", sk.Name, len(sk.Files), MaxFiles)
	}
	total := 0
	for _, rel := range slices.Sorted(maps.Keys(sk.Files)) {
		total += len(sk.Files[rel])
		for d := path.Dir(rel); d != "."; d = path.Dir(d) {
			if _, ok := sk.Files[d]; ok {
				return fmt.Errorf("skill %s: %s is both a file and a folder", sk.Name, d)
			}
		}
	}
	if total > MaxBytes {
		return fmt.Errorf("skill %s is larger than %d MiB", sk.Name, MaxBytes>>20)
	}
	entry, ok := sk.Files[Entry]
	if !ok {
		return fmt.Errorf("skill %s has no %s", sk.Name, Entry)
	}
	keys, err := frontMatter(entry)
	if err != nil {
		return fmt.Errorf("skill %s: %s %v", sk.Name, Entry, err)
	}
	switch name, desc := keys["name"], keys["description"]; {
	case name != sk.Name:
		return fmt.Errorf("skill %s: the name in %s is %q, but the folder is %q. Use the same name", sk.Name, Entry, name, sk.Name)
	case strings.TrimSpace(desc) == "":
		return fmt.Errorf("skill %s: %s has no description. The agents read it to choose the skill", sk.Name, Entry)
	case utf8.RuneCountInString(desc) > MaxDescription:
		return fmt.Errorf("skill %s: its description is longer than %d characters", sk.Name, MaxDescription)
	default:
		sk.Description = desc
	}
	return nil
}

func pathProblem(rel string) string {
	switch {
	case rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") || strings.ContainsRune(rel, 0):
		return fmt.Sprintf("%q is not a path inside the skill", rel)
	case path.Clean(rel) != rel || rel == ".": // ".." and "../x" are clean: the dot-name rule below refuses them
		return fmt.Sprintf("%q is not a clean path inside the skill", rel)
	case !utf8.ValidString(rel):
		return fmt.Sprintf("%q is not UTF-8", rel)
	}
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return fmt.Sprintf("%s: a name starting with a dot is left to the skill's own repository", rel)
		}
	}
	return ""
}

// EntryName: the name SKILL.md's front matter gives (an ask's proposed skill is named by its text alone).
func EntryName(data []byte) (string, error) {
	keys, err := frontMatter(data)
	if err != nil {
		return "", err
	}
	return keys["name"], nil
}

// frontMatter reads SKILL.md's leading `---` block: key: value lines, quotes taken off.
func frontMatter(data []byte) (map[string]string, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return nil, errors.New("has no front matter. Its first line must be ---")
	}
	out := map[string]string{}
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "---" {
			return out, nil
		}
		if line == "" || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		out[strings.TrimSpace(k)] = v
	}
	return nil, errors.New("front matter has no closing --- line")
}

// ReadDir reads one skill's folder: non-files refused, dot-names left out, the read stops at the limits.
func ReadDir(fsys sys.FS, dir string) (Skill, error) {
	dir = filepath.Clean(dir)
	sk := Skill{Name: filepath.Base(dir), Files: map[string][]byte{}}
	info, err := fsys.Lstat(dir)
	if err != nil {
		return Skill{}, fmt.Errorf("cannot read %s: %w", dir, err)
	}
	if !info.IsDir() {
		return Skill{}, fmt.Errorf("%s is not a folder", dir)
	}
	entries, err := fsys.ReadTree(dir, sys.TreeLimits{Entries: MaxFiles * 2, Bytes: MaxBytes + 1,
		Skip: func(name string) bool { return strings.HasPrefix(path.Base(name), ".") }})
	switch {
	case errors.Is(err, sys.ErrTreeLimit):
		return Skill{}, fmt.Errorf("%s has more than %d files or more than %d MiB", dir, MaxFiles, MaxBytes>>20)
	case err != nil:
		return Skill{}, fmt.Errorf("cannot read %s: %w", dir, err)
	}
	for _, e := range entries {
		switch {
		case e.Mode.IsDir():
		case e.Link != "" && e.Mode.IsRegular():
			return Skill{}, fmt.Errorf("%s: %s is a hard link to %s. Only plain files are allowed", dir, e.Name, e.Link)
		case e.Mode&fs.ModeSymlink != 0 || e.Link != "":
			return Skill{}, fmt.Errorf("%s: %s is a symbolic link. Only plain files are allowed", dir, e.Name)
		case !e.Mode.IsRegular():
			return Skill{}, fmt.Errorf("%s: %s is not a plain file", dir, e.Name)
		default:
			sk.Files[e.Name] = e.Data
		}
	}
	return sk, nil
}

// ReadPath reads a skill folder or a folder of skills (in name order), each checked.
func ReadPath(fsys sys.FS, dir string) ([]Skill, error) {
	dir = filepath.Clean(dir)
	if info, err := fsys.Lstat(filepath.Join(dir, Entry)); err == nil && info.Mode().IsRegular() {
		sk, err := ReadDir(fsys, dir)
		if err != nil {
			return nil, err
		}
		if err := Check(&sk); err != nil {
			return nil, err
		}
		return []Skill{sk}, nil
	}
	all, err := ReadAll(fsys, dir)
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("%s holds no skill. A skill's folder holds %s, and a folder of skills holds such folders", dir, Entry)
	}
	return all, nil
}

// ReadAll reads every skill folder below dir, checked (others and dot-names left out); a missing dir holds none.
func ReadAll(fsys sys.FS, dir string) ([]Skill, error) {
	entries, err := fsys.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", dir, err)
	}
	var out []Skill
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || !e.IsDir() {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		if info, err := fsys.Lstat(filepath.Join(sub, Entry)); err != nil || !info.Mode().IsRegular() {
			continue
		}
		sk, err := ReadDir(fsys, sub)
		if err != nil {
			return nil, err
		}
		if err := Check(&sk); err != nil {
			return nil, err
		}
		out = append(out, sk)
	}
	slices.SortFunc(out, func(a, b Skill) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}
