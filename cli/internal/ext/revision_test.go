//go:build aboxtesthooks

package ext

import (
	"slices"
	"strings"
	"testing"
)

// A provider's contract revision is compared with the registry's.

// helloProviding: the outside hello tree, its hello service providing repo-host@1 with the revision key extra ("" for
// none, else `, "revision": N`).
func helloProviding(extra string) map[string][]byte {
	files := outsideHello()
	files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"agents":`,
		`"provides": {"repo-host@1": {"service": "hello"`+extra+`}}, "agents":`, 1))
	return files
}

func TestARevisionEqualToTheRegistrysIsNeitherWarnedNorRefused(t *testing.T) {
	// the registry's own revision (repo-host@1 revision 4)
	if m, problems := loadOutside(t, helloProviding(`, "revision": 4`)); problems != nil || m.Warnings != nil {
		t.Errorf("revision 4: problems %q, warnings %q", problems, m.Warnings)
	}
	// no key is revision 1
	t.Cleanup(PlantRegistryRevision("repo-host@1", 1))
	for _, extra := range []string{"", `, "revision": 1`} {
		m, problems := loadOutside(t, helloProviding(extra))
		if problems != nil || m.Warnings != nil {
			t.Errorf("%q: problems %q, warnings %q", extra, problems, m.Warnings)
		}
	}
}

// A provider built for an older revision loads, with a warning naming both revisions and the optional operations.
func TestAnOlderRevisionIsAWarningNamingBothAndTheOptionalOperations(t *testing.T) {
	withRelease(t, "0.25.3")
	t.Cleanup(PlantRegistryRevision("repo-host@1", 2))
	m, problems := loadOutside(t, helloProviding(""))
	if problems != nil {
		t.Fatal(strings.Join(problems, "\n"))
	}
	want := []string{"provides.repo-host@1: built for repo-host@1 revision 1, and this abox (0.25.3) has revision 2, " +
		"so it may lack the optional operations access, account. abox works without them. A version of the extension built " +
		"for revision 2 has them"}
	if !slices.Equal(m.Warnings, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(m.Warnings, "\n"), strings.Join(want, "\n"))
	}
	root := t.TempDir()
	if v := ValidateOutside(FilesReader(root, helloProviding("")), root, nil); !v.OK || !slices.Equal(v.Warnings, want) {
		t.Errorf("validate: %+v", v)
	}
}

// The warning names what may be missing and says it again with the pronoun that fits, so a contract with no optional
// operation, or one, never reads "without them".
func TestTheOlderRevisionsWarningNamesWhatItLacksWithItsPronoun(t *testing.T) {
	for _, c := range []struct {
		optional      []string
		what, pronoun string
	}{
		{nil, "what a later revision added", "it"},
		{[]string{"access"}, "the optional operation access", "it"},
		{[]string{"access", "stream"}, "the optional operations access, stream", "them"},
	} {
		if what, pronoun := lacking(c.optional); what != c.what || pronoun != c.pronoun {
			t.Errorf("%q: %q, %q; want %q, %q", c.optional, what, pronoun, c.what, c.pronoun)
		}
	}
}

// A provider built for a newer revision is refused at its key, naming both, as a newer manifest format is.
func TestANewerRevisionIsRefusedNamingBoth(t *testing.T) {
	withRelease(t, "0.25.3")
	t.Cleanup(PlantRegistryRevision("repo-host@1", 1))
	m, problems := loadOutside(t, helloProviding(`, "revision": 2`))
	want := "extension.json:6:52: provides.repo-host@1.revision: built for repo-host@1 revision 2, " +
		"and this abox (0.25.3) has revision 1. Update abox, or use a version of the extension written for this abox"
	if len(problems) != 1 || !strings.HasPrefix(problems[0], "extension hello: ") || !strings.HasSuffix(problems[0], want) {
		t.Fatalf("got\n%s\nwant one ending\n%s", strings.Join(problems, "\n"), want)
	}
	if m == nil || m.Warnings != nil {
		t.Errorf("manifest %v, warnings %q", m, m.Warnings)
	}
	// a revision outside 1-999 is Check's problem alone, not compared
	_, problems = loadOutside(t, helloProviding(`, "revision": 1000`))
	if len(problems) != 1 || !strings.Contains(problems[0], "revision 1000 must be 1-999") {
		t.Errorf("%q", problems)
	}
}

// ext validate --installed (the upgrade's check, run by the target's binary) carries an entry's warnings.
func TestTheInstalledValidationCarriesTheWarnings(t *testing.T) {
	m := &Manifest{ID: "hello", Version: "1.0.0", Warnings: []string{"provides.repo-host@1: built for revision 1"}}
	v := ValidateEntries([]OutsideEntry{{ID: "hello", Manifest: m}})
	if !v.OK || len(v.Extensions) != 1 || !slices.Equal(v.Extensions[0].Warnings, m.Warnings) {
		t.Errorf("%+v", v)
	}
}
