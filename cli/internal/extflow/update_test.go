package extflow

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// A tree changed since approval is fetched again at its pinned commit (a repair).
func TestAPinnedCommitIsFetchedAgainOnlyForARepair(t *testing.T) {
	pin := strings.Repeat("ef", 20)
	src := &ext.Source{Kind: "git", Location: "https://example.com/acme/outside-hello", Ref: pin}
	if from, pinned, err := UpdateFrom("outside-hello", src, "", false); err != nil || !pinned || from != "" {
		t.Errorf("an update: %q %v %v", from, pinned, err)
	}
	if from, pinned, err := UpdateFrom("outside-hello", src, "", true); err != nil || pinned || from != src.Location+"@"+pin {
		t.Errorf("a repair: %q %v %v", from, pinned, err)
	}
	if from, _, err := UpdateFrom("outside-hello", src, "v2.0.0", true); err != nil || from != src.Location+"@v2.0.0" {
		t.Errorf("a repair at a ref: %q %v", from, err)
	}
}

// The box's hints are runnable there (`sudo abox`), so a client rewrites them to `abox -b BOX`.
func TestTheUpdatesHintsAreTheBoxs(t *testing.T) {
	_, _, err := UpdateFrom("outside-hello", nil, "", false)
	if err == nil || err.Error() != "outside-hello has no record of its source. Run sudo abox ext update outside-hello --from SOURCE" {
		t.Errorf("no source: %v", err)
	}
	v := &View{Cat: ext.Catalog{}}
	if got := v.admits(Env{}, "", &ext.Manifest{ID: "outside-hello"}, nil, "outside-hello"); len(got) != 1 ||
		got[0] != "outside-hello is not in the catalog. Run sudo abox ext add --from SOURCE to add it" {
		t.Errorf("not in the catalog: %q", got)
	}
}
