package apply

import (
	"reflect"
	"sort"

	"github.com/taseenb/abox/cli/internal/box"
)

// projectChanges: the names of the projects src adds, removes and changes (members or fields as written) against old.
func projectChanges(old, src []byte) (added, removed, changed []string) {
	before, after := projectsIn(old), projectsIn(src)
	for name, p := range after {
		q, was := before[name]
		switch {
		case !was:
			added = append(added, name)
		case !reflect.DeepEqual(p, q):
			changed = append(changed, name)
		}
	}
	for name := range before {
		if _, is := after[name]; !is {
			removed = append(removed, name)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(changed)
	return added, removed, changed
}

type projectFields struct {
	repos                       []string
	maxParallelRuns, timeoutMin box.Number
}

func projectsIn(data []byte) map[string]projectFields {
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil
	}
	out := map[string]projectFields{}
	for _, p := range box.ConfigFrom(doc).Projects {
		out[p.Name] = projectFields{p.Repos, p.MaxParallelRuns, p.OwnTimeoutMin()}
	}
	return out
}
