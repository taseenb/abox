package box

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"
)

// The box keeps what the repo host says of each repository's visibility (repo-host@1's repo: private) and warns
// when it watches both kinds: text in a public repository's issues can steer the agents into the private ones.

const VisibilityWarning = "this box watches public and private repositories: text in a public repository's issues can steer the " +
	"agents into the private ones' code and values. One trust domain per box (https://abox.my/docs/security/what-you-should-do/)."

func RepoVisibilityFile(p Paths) string { return filepath.Join(p.StateDir, "repo-visibility.json") }

type visibilityFile struct {
	Schema int                        `json:"schema"`
	Repos  map[string]visibilityEntry `json:"repos"`
}

type visibilityEntry struct {
	Visibility string `json:"visibility"`
	Checked    string `json:"checked"`
}

func ReadVisibility(data []byte) map[string]string {
	var f visibilityFile
	known := map[string]string{}
	if json.Unmarshal(data, &f) != nil {
		return known
	}
	for slug, e := range f.Repos {
		if e.Visibility == "public" || e.Visibility == "private" {
			known[strings.ToLower(slug)] = e.Visibility
		}
	}
	return known
}

func MergeVisibility(data []byte, found map[string]string, now time.Time) []byte {
	var f visibilityFile
	if json.Unmarshal(data, &f) != nil || f.Repos == nil {
		f = visibilityFile{Repos: map[string]visibilityEntry{}}
	}
	f.Schema = 1
	for slug, v := range found {
		f.Repos[strings.ToLower(slug)] = visibilityEntry{Visibility: v, Checked: now.UTC().Format(time.RFC3339)}
	}
	out, _ := json.MarshalIndent(f, "", "  ")
	return append(out, '\n')
}

func VisibilityMix(slugs []string, known map[string]string) (public, private []string) {
	for _, s := range slugs {
		switch known[strings.ToLower(s)] {
		case "public":
			public = append(public, s)
		case "private":
			private = append(private, s)
		}
	}
	return public, private
}
