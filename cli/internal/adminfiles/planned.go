package adminfiles

import (
	"slices"
)

// VerbKinds: the kinds verb takes, sorted: new those with a skeleton, edit also the single files'.
func (t *Tree) VerbKinds(verb string) []string {
	kinds := t.verbKinds(verb)
	if verb == "edit" {
		kinds = append(kinds, t.singles()...)
		slices.Sort(kinds)
	}
	return kinds
}

// Names: the names of kind's pieces in the admin's tree (~/.abox/DIR), sorted; none for a single file's kind.
func (t *Tree) Names(kind string) ([]string, error) {
	if t.Single(kind) {
		return nil, nil
	}
	tree, err := t.Entries(t.Source)
	if err != nil {
		return nil, err
	}
	var names []string
	for key := range pieceFiles(t, tree) {
		if key[0] == kind && !slices.Contains(names, key[1]) {
			names = append(names, key[1])
		}
	}
	slices.Sort(names)
	return names, nil
}
