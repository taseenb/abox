package ext

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A bare client checks the release harness env prefixes from box.ReleaseEnvPrefixes, built from the release manifests.
func TestTheBuiltInEnvPrefixesAreTheReleasesManifests(t *testing.T) {
	cat, _ := Load(sys.OSFS{NoSync: true}, filepath.Join("..", "..", "..", "extensions"), OriginAbox)
	var rel []string
	for _, id := range cat.Harnesses() {
		if p := cat[id].HarnessProfile(); p != nil {
			rel = append(rel, p.EnvPrefixes...)
		}
	}
	slices.Sort(rel)
	rel = slices.Compact(rel)
	if !slices.Contains(rel, "OPENCODE_") || !slices.Equal(rel, box.ReleaseEnvPrefixes) {
		t.Fatalf("box.ReleaseEnvPrefixes drifted from extensions/*/extension.json's env_prefixes:\n got %v\nwant %v", box.ReleaseEnvPrefixes, rel)
	}
}
