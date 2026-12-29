package ext

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/contract"
)

// The contracts' revisions: a provider names the revision of each contract it is built for (provides.K.revision, no
// key: 1), and loading its manifest compares it with this release's registry (the binary's copy: an upgrade's check
// runs the target release's binary, so it compares with the target's). A provider built for an older revision is a
// warning naming both revisions and the operations it may lack (the contract's optional ones, which the core reads as
// absent when the provider answers 404); one built for a newer revision is refused, as a newer manifest format is.

// registryContract: a contract's revision and optional operations in this release's registry.
type registryContract struct {
	revision int
	optional []string
}

// registryRevisions: the registry's contracts by name (repo-host@1), read once from the binary's copies.
var registryRevisions = revisionsOf(authoring, initContracts)

// revisionsOf: each contract's revision and optional operations under dir of fsys. A contract that does not parse is
// the binary's own fault (TestEveryRegistryContractParses), so it panics.
func revisionsOf(fsys fs.FS, dir string) map[string]registryContract {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		panic(err)
	}
	out := map[string]registryContract{}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "lib" {
			continue
		}
		c, err := contract.Load(func(name string) ([]byte, error) { return fs.ReadFile(fsys, filepath.ToSlash(name)) }, dir, e.Name())
		if err != nil {
			panic(err)
		}
		out[e.Name()] = registryContract{revision: c.Revision, optional: c.Optional}
	}
	return out
}

// checkRevisions: the refusals (a provider built for a newer revision than the registry's) and the warnings (an older
// one) of m's provided contracts, in name order. A contract the registry lacks, or a revision outside 1-RevisionMax,
// is Check's problem, not compared here.
func (m *Manifest) checkRevisions(label string) (refusals, warnings []string) {
	for _, k := range sortedKeys(m.Provides) {
		reg, known := registryRevisions[k]
		have := m.Provides[k].RevisionOf()
		if !known || have < 1 || have > RevisionMax || have == reg.revision {
			continue
		}
		if have > reg.revision {
			refusals = append(refusals, fmt.Sprintf("extension %s: provides.%s.revision: built for %s revision %d, "+
				"and this abox (%s) has revision %d. Update abox, or use a version of the extension written for this "+
				"abox", label, k, k, have, releaseVersion(), reg.revision))
			continue
		}
		lacks, them := lacking(reg.optional)
		warnings = append(warnings, fmt.Sprintf("provides.%s: built for %s revision %d, and this abox (%s) has "+
			"revision %d, so it may lack %s. abox works without %s. A version of the extension built for revision "+
			"%d has %s", k, k, have, releaseVersion(), reg.revision, lacks, them, reg.revision, them))
	}
	return refusals, warnings
}

// lacking: what a provider built for an older revision may lack (the contract's optional operations, else what a
// later revision added), and the pronoun that names it again.
func lacking(optional []string) (what, pronoun string) {
	switch len(optional) {
	case 0:
		return "what a later revision added", "it"
	case 1:
		return "the optional operation " + optional[0], "it"
	}
	return "the optional operations " + strings.Join(optional, ", "), "them"
}
