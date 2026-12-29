package ext

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/buildinfo"
)

// The manifest says which abox it is for.

func withRelease(t *testing.T, version string) {
	t.Helper()
	was := buildinfo.Version
	buildinfo.Version = version
	t.Cleanup(func() { buildinfo.Version = was })
}

func validateHello(t *testing.T, manifest string) []string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "tree")
	files := outsideHello()
	files["extension.json"] = []byte(manifest)
	return ValidateOutside(FilesReader(root, files), root, nil).Problems
}

// A tree written for a newer format is refused with one problem naming both formats and the release, never with the
// unknown keys of the newer format.
func TestANewerFormatIsOneProblemNamingBoth(t *testing.T) {
	withRelease(t, "0.25.2")
	got := validateHello(t, `{"format": 2, "id": "hello", "version": "1.0.0", "name": "Hello", "description": "d",
  "newer_key": {"x": 1}}`)
	want := []string{"extension hello: written for manifest format 2, and this abox (0.25.2) reads manifest format 1 " +
		"only. Update abox, or use a version of the extension written for this abox"}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A release that reads formats 2 to 3 refuses a format-1 tree the other way.
func TestAnOlderFormatIsRefusedTheOtherWay(t *testing.T) {
	err := formatProblem(1, 2, 3, "0.30.0")
	want := "written for manifest format 1, and this abox (0.30.0) reads manifest formats 2 to 3. Use a newer version " +
		"of the extension written for this abox"
	if err == nil || err.Error() != want {
		t.Errorf("got %v, want %s", err, want)
	}
	for _, in := range []int{0, 2, 3} {
		if err := formatProblem(in, 2, 3, "0.30.0"); err != nil {
			t.Errorf("format %d: %v", in, err)
		}
	}
}

// Format 1 and no format read the same; a format that is not a positive whole number is a decode problem at its key.
func TestTheFormatIsAPositiveWholeNumber(t *testing.T) {
	const tail = `"id": "hello", "version": "1.0.0", "name": "Hello", "description": "d", "icon": "icon.png"}`
	for _, ok := range []string{`{` + tail, `{"format": 1, ` + tail} {
		if got := validateHello(t, ok); len(got) != 0 {
			t.Errorf("%s: %q", ok, got)
		}
	}
	for _, bad := range []string{`0`, `-1`, `1.5`, `"1"`} {
		got := validateHello(t, `{"format": `+bad+`, `+tail)
		if len(got) != 1 || !strings.Contains(got[0], "extension.json:1:12: format: a positive whole number") {
			t.Errorf("format %s: %q", bad, got)
		}
	}
}

func TestTheAboxRangeForms(t *testing.T) {
	for _, ok := range []string{">=0.25.2", "<0.27.0", ">=0.25.2 <0.27.0", ">=0.25.2,<0.27.0", ">=0.25.2, <0.27.0", "<1.0.0 >=0.25.0"} {
		if _, _, err := parseRange(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "^0.25", "0.25.2", ">0.25.2", ">=0.25", "<=0.27.0", ">=0.25.2 <0.27.0 <0.28.0",
		">=0.25.2  <0.27.0", ">=0.25.2 >=0.26.0", "<0.27.0 <0.28.0", ">=0.27.0 <0.27.0", ">=v0.25.2"} {
		if _, _, err := parseRange(bad); err == nil {
			t.Errorf("%q: read", bad)
		}
	}
	got := validateHello(t, `{"id": "hello", "version": "1.0.0", "abox": "^0.25", "name": "Hello", "description": "d"}`)
	if len(got) != 1 || !strings.Contains(got[0], `extension.json:1:45: abox: "^0.25" is not a version range. Write >=X.Y.Z, <X.Y.Z, or both`) {
		t.Errorf("got %q", got)
	}
}

// One function decides: a dev version compares as its base, an unstamped build reads every range.
func TestAboxOutsideDecides(t *testing.T) {
	for _, c := range []struct {
		r, version string
		outside    bool
	}{
		{"", "0.25.2", false},
		{">=0.25.2", "0.25.2", false},
		{">=0.25.2", "0.25.2-dev", false},
		{">=0.25.2", "0.25.1", true},
		{">=0.25.3", "0.25.2-dev", true},
		{"<0.26.0", "0.26.0", true},
		{"<0.26.0", "0.25.9", false},
		{">=0.25.2 <0.26.0", "0.26.0-dev", true},
		{">=0.25.2,<0.26.0", "0.25.5", false},
		{">=9.0.0", "dev", false},
	} {
		if got := AboxOutside(AboxRange(c.r), c.version) != ""; got != c.outside {
			t.Errorf("%q with abox %s: outside %v, want %v", c.r, c.version, got, c.outside)
		}
	}
	want := `abox ">=0.26.0" does not include abox 0.25.2. Use a version of the extension written for abox 0.25.2, ` +
		"or an abox version in that range"
	if got := AboxOutside(">=0.26.0", "0.25.2"); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

// Outside the range: the validation (and so ext add, ext update, the upgrade's check with the target's binary and the
// doctor's rows, which all load the tree through it) refuses it at the key, naming the range and the version.
func TestAnAboxOutsideTheRangeIsRefusedAtTheKey(t *testing.T) {
	const manifest = `{"id": "hello", "version": "1.0.0", "abox": ">=0.26.0", "name": "Hello", "description": "d", "icon": "icon.png"}`
	withRelease(t, "0.25.2-dev")
	got := validateHello(t, manifest)
	if len(got) != 1 || !strings.HasPrefix(got[0], "extension hello: ") ||
		!strings.HasSuffix(got[0], `extension.json:1:37: abox ">=0.26.0" does not include abox 0.25.2-dev. Use a version `+
			`of the extension written for abox 0.25.2-dev, or an abox version in that range`) {
		t.Errorf("got %q", got)
	}
	withRelease(t, "0.26.0")
	if got := validateHello(t, manifest); len(got) != 0 {
		t.Errorf("abox 0.26.0: %q", got)
	}
	// the range comes first, before the keys this abox does not read
	got = validateHello(t, `{"id": "hello", "version": "1.0.0", "abox": "<0.26.0", "name": "Hello", "description": "d", "icon": "icon.png", "newer": 1}`)
	if len(got) != 2 || !strings.Contains(got[0], `abox "<0.26.0" does not include abox 0.26.0`) ||
		!strings.Contains(got[1], "newer: unknown key") {
		t.Errorf("got %q", got)
	}
	// the installed trees, as the doctor and ext validate --installed read them
	withRelease(t, "0.25.2")
	cat := t.TempDir()
	files := outsideHello()
	files["extension.json"] = []byte(manifest)
	addOutside(t, cat, "hello", files)
	entries := ReadOutside(osReader(), cat, nil)
	if len(entries) != 1 || !slices.ContainsFunc(entries[0].Problems, func(p string) bool {
		return strings.HasPrefix(p, "extension hello: ") && strings.Contains(p, `abox ">=0.26.0" does not include abox 0.25.2`)
	}) {
		t.Errorf("entries %+v", entries)
	}
}

// A manifest's decode lines and its rules' lines carry one name, its id, not its folder's.
func TestOneManifestsProblemsCarryItsID(t *testing.T) {
	root := filepath.Join(t.TempDir(), "nope")
	got := ValidateOutside(FilesReader(root, map[string][]byte{"extension.json": []byte(
		`{"id": "nope-smoke", "version": "1.0", "name": "Nope", "description": "d", "sevrices": {}}`)}), root, nil).Problems
	if len(got) < 2 {
		t.Fatalf("got %q", got)
	}
	for _, line := range got {
		if !strings.HasPrefix(line, "extension nope-smoke: ") {
			t.Errorf("%q does not name nope-smoke", line)
		}
	}
	if !slices.ContainsFunc(got, func(l string) bool { return strings.Contains(l, "sevrices: unknown key") }) ||
		!slices.ContainsFunc(got, func(l string) bool { return strings.Contains(l, `version "1.0" is not MAJOR.MINOR.PATCH`) }) {
		t.Errorf("got %q", got)
	}
}
