// Package firstparty holds abox's own skills, embedded in the binary: `abox` (what abox is and which command does
// what) and `abox-extension-developer` (how to write an extension). `abox ask` reads them into a model's context and
// `abox skills export` writes them for the user's own coding agent; abox never installs them on a box (a run's agents
// get a skill only through `abox skills add`).
package firstparty

import (
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/buildinfo"
)

// The skills' folders; each holds SKILL.md and its references/. A file's text says __VERSION__ where the abox version
// goes. abox's references/commands.md and references/config.md are generated, held equal to the command registry and
// the configuration's type by TestFirstPartySkillsFresh (cmd/abox). The developer skill's references made from the
// extension code (its manifest's reference, schema and example) are ext.DeveloperReferences', which `abox skills
// export` adds.
//
//go:embed abox abox-extension-developer
var embedded embed.FS

// VersionMark: the word each file's text holds where the abox version goes.
const VersionMark = "__VERSION__"

var names = []string{"abox", "abox-extension-developer"}

// Names: the skills, sorted.
func Names() []string { return append([]string(nil), names...) }

// File is one file of a skill: Path from the skill's folder, slash-separated.
type File struct {
	Path string
	Data []byte
}

// Files: the skill's files for this abox version, sorted by path (SKILL.md among them).
func Files(name string) ([]File, error) { return Render(name, buildinfo.Version) }

// Render: the skill's files with version in place of the mark, sorted by path.
func Render(name, version string) ([]File, error) {
	if !slices.Contains(names, name) {
		return nil, fmt.Errorf("no skill %q. abox has %s", name, strings.Join(names, ", "))
	}
	r := strings.NewReplacer(VersionMark, version)
	var out []File
	err := fs.WalkDir(embedded, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := embedded.ReadFile(p)
		if err != nil {
			return err
		}
		out = append(out, File{Path: strings.TrimPrefix(p, name+"/"), Data: []byte(r.Replace(string(data)))})
		return nil
	})
	if err != nil {
		panic(fmt.Sprintf("firstparty: the embedded skill %s: %v", name, err)) // the binary's own files
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// Skill: the skill's SKILL.md and its other files by path (references/…), for this abox version.
func Skill(name string) (text string, refs map[string]string, err error) {
	files, err := Files(name)
	if err != nil {
		return "", nil, err
	}
	refs = map[string]string{}
	for _, f := range files {
		if f.Path == "SKILL.md" {
			text = string(f.Data)
		} else {
			refs[f.Path] = string(f.Data)
		}
	}
	return text, refs, nil
}

var versionLine = regexp.MustCompile(`(?m)^[ \t]+abox-version:[ \t]*"?([^"\s]+)"?[ \t]*$`)

// Version: the abox version a SKILL.md's front matter names (metadata.abox-version), "" when it names none.
func Version(skillMD []byte) string {
	text := strings.ReplaceAll(string(skillMD), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return ""
	}
	front, _, ok := strings.Cut(text[4:], "\n---")
	if !ok {
		return ""
	}
	if m := versionLine.FindStringSubmatch(front); m != nil {
		return m[1]
	}
	return ""
}
