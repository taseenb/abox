package box

import (
	"strings"
	"testing"
)

// tree builds tree entries from paths: a path ending in / is a directory, "path=content" a file, "@path" a link.
func tree(specs ...string) []TreeEntry {
	var out []TreeEntry
	for _, s := range specs {
		switch {
		case strings.HasPrefix(s, "@"):
			out = append(out, TreeEntry{Path: s[1:], Kind: EntryOther})
		case strings.HasSuffix(s, "/"):
			out = append(out, TreeEntry{Path: strings.TrimSuffix(s, "/"), Kind: EntryDir})
		default:
			p, content, _ := strings.Cut(s, "=")
			out = append(out, TreeEntry{Path: p, Kind: EntryFile, Data: []byte(content)})
		}
	}
	return out
}

const (
	skillMD   = "---\nname: review-checklist\ndescription: what to check in a review\n---\n# Review\n"
	agentMD   = "---\ndescription: writes the docs\nmode: subagent\n---\nYou write docs.\n"
	commandMD = "---\ndescription: deploy the preview\n---\nDeploy $ARGUMENTS\n"
)

func TestEditorDropping(t *testing.T) {
	for name, want := range map[string]bool{
		"x.md~": true, "#x.md#": true, ".#x.md": true, ".x.md.swp": true, ".x.md.swo": true, ".x.swx": true, ".DS_Store": true,
		"x.md": false, "SKILL.md": false, "#": false, "##": false, "notes#": false, "x.swp": false, ".env": false, "a~b": false,
	} {
		if got := EditorDropping(name); got != want {
			t.Errorf("%q: %v", name, got)
		}
	}
}
