package apply

import (
	"slices"
	"testing"
)

func TestThePlanNamesTheProjectsAddedRemovedAndChanged(t *testing.T) {
	old := []byte(`{"repos": [{"slug": "o/r"}, {"slug": "a/b"}], "projects": [{"name": "keep", "repos": ["o/r"]},
		{"name": "gone", "repos": ["a/b"]}, {"name": "more", "repos": ["a/b"], "timeout_min": 30}]}`)
	src := []byte(`{"repos": [{"slug": "o/r"}, {"slug": "a/b"}], "projects": [{"name": "keep", "repos": ["o/r"]},
		{"name": "more", "repos": ["a/b"], "timeout_min": 45}, {"name": "new", "repos": ["o/r"]}]}`)
	added, removed, changed := projectChanges(old, src)
	if !slices.Equal(added, []string{"new"}) || !slices.Equal(removed, []string{"gone"}) || !slices.Equal(changed, []string{"more"}) {
		t.Errorf("added %v, removed %v, changed %v", added, removed, changed)
	}
	if added, removed, changed := projectChanges(nil, []byte(`{"repos": []}`)); added != nil || removed != nil || changed != nil {
		t.Errorf("no projects either side: %v %v %v", added, removed, changed)
	}
}
