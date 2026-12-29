package harnesscmd

import (
	"slices"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// A project's name is no command word and no alias verb: box keeps its own copy of both lists (it imports neither
// package), and this holds it complete.
func TestTheProjectReservedWordsHoldEveryCommandWordAndAliasVerb(t *testing.T) {
	words := append(append([]string(nil), ext.CoreWords...), "project")
	for _, w := range words {
		if box.ProjectReservedWords[w] != box.ProjectCommandWord {
			t.Errorf("the command word %q is not reserved as one (%q)", w, box.ProjectReservedWords[w])
		}
	}
	for w := range aliasVerbs {
		if _, ok := box.ProjectReservedWords[w]; !ok {
			t.Errorf("the alias verb %q is not reserved", w)
		}
	}
	for w, why := range box.ProjectReservedWords {
		if _, verb := aliasVerbs[w]; why == box.ProjectAliasVerb && !verb {
			t.Errorf("%q is reserved as an alias verb and is none", w)
		}
		if why == box.ProjectCommandWord && !slices.Contains(words, w) {
			t.Errorf("%q is reserved as a command word and is none", w)
		}
	}
}
