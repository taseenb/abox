package box

import (
	"strings"
	"testing"
)

// GitHub's ghost is refused in the box's list and a project's, in any case; a login that only starts with
// it, or another source's ghost, is a person like any other.
func TestGhostIsNeverListed(t *testing.T) {
	for _, tc := range []struct{ name, people, project, path string }{
		{"the box's list", `[{"name": "a", "ids": ["github:alice", "github:ghost"]}]`, "", "people[0].ids[1]"},
		{"any case", `[{"name": "a", "ids": ["github:GHOST"]}]`, "", "people[0].ids[0]"},
		{"a project's list", `[]`, `[{"name": "a", "ids": ["github:ghost"]}]`, "projects[0].people[0].ids[0]"},
		{"a login that starts with it", `[{"name": "a", "ids": ["github:ghostly", "slack:ghost"]}]`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(projectsDoc, `"limits": {},`, `"limits": {}, "people": `+tc.people+`,`, 1)
			if tc.project != "" {
				text = strings.Replace(text, `"max_parallel_runs": 2}`, `"max_parallel_runs": 2, "people": `+tc.project+`}`, 1)
			}
			got := Validate(parsed(t, text))
			if tc.path == "" {
				if len(got) != 0 {
					t.Fatalf("problems %v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Path != tc.path || got[0].Message != "github:ghost names a deleted account and cannot be listed" {
				t.Fatalf("problems %v, want %s", got, tc.path)
			}
		})
	}
}
