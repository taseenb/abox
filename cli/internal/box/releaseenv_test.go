package box

import (
	"slices"
	"testing"
)

// With no release tree (a bare client), the env prefixes are the built-in table's: OPENCODE_X is refused locally.
func TestABareClientChecksTheBuiltInEnvPrefixes(t *testing.T) {
	old := harnessLoader.load
	SetHarnessLoader(func(string) HarnessSet { return HarnessSet{} })
	defer SetHarnessLoader(old)
	if got := HarnessEnvPrefixes(); !slices.Equal(got, ReleaseEnvPrefixes) {
		t.Errorf("prefixes %v, want the built-in %v", got, ReleaseEnvPrefixes)
	}
	if !HarnessEnvReserved("OPENCODE_X", "zen", HarnessEnvPrefixes(), nil) {
		t.Error("OPENCODE_X passes a bare client")
	}
}

// On the box, the prefs session.prefs writes are the installed manifests' (the harness set's), not the binary's table
// ; a bare client's are the table's.
func TestTheBoxsPrefsAreTheInstalledManifests(t *testing.T) {
	stub := []ReleasePref{{Path: ".config/stub/prefs.json", Max: 100, JSON: true}}
	old := harnessLoader.load
	t.Cleanup(func() { SetHarnessLoader(old) })
	saved := extraReleaseDirs
	t.Cleanup(func() { extraReleaseDirs = saved })
	extraReleaseDirs = []string{t.TempDir()} // a key of its own in the set cache
	SetHarnessLoader(func(string) HarnessSet { return HarnessSet{} })
	if got := Harnesses().SessionPrefs(); !slices.Equal(got, ReleasePrefs()) {
		t.Errorf("a bare client's prefs %v, want the table's %v", got, ReleasePrefs())
	}
	extraReleaseDirs = []string{t.TempDir()}
	SetHarnessLoader(func(string) HarnessSet {
		return HarnessSet{IDs: []string{"stubharness"}, Prefs: map[string][]ReleasePref{"stubharness": stub}}
	})
	if got := Harnesses().SessionPrefs(); !slices.Equal(got, stub) {
		t.Errorf("the box's prefs %v, want the installed manifest's %v", got, stub)
	}
}

// A repo host's env_prefixes add to the core's fixed names: a repository value and a provider's variable
// under one are refused, with no key exception; the fixed names stay reserved with none declared.
func TestARepoHostsEnvPrefixesAreReserved(t *testing.T) {
	old := harnessLoader.load
	t.Cleanup(func() { SetHarnessLoader(old) })
	saved := extraReleaseDirs
	t.Cleanup(func() { extraReleaseDirs = saved })
	extraReleaseDirs = []string{t.TempDir()} // a key of its own in the set cache
	SetHarnessLoader(func(string) HarnessSet {
		return HarnessSet{IDs: []string{"stubharness"}, RepoHostEnvPrefixes: []string{"GITLAB_"}}
	})
	if got := RepoHostEnvPrefixes(); !slices.Equal(got, []string{"GITLAB_"}) {
		t.Fatalf("the repo hosts' prefixes %v", got)
	}
	for _, name := range []string{"GITLAB_TOKEN", "GITLAB_API_KEY", "GH_TOKEN", "GITHUB_X"} {
		if RepoValueNameProblem(name) == "" {
			t.Errorf("%s passes as a repository value", name)
		}
	}
	if !providerEnvReserved("gitlab", "GITLAB_API_KEY") || !providerEnvReserved("zen", "GITLAB_TOKEN") {
		t.Error("a provider exports a variable under a repo host's prefix")
	}
	if p := RepoValueNameProblem("GITLABX"); p != "" || providerEnvReserved("zen", "GITLABX") {
		t.Errorf("a name outside the prefix is refused: %q", p)
	}
}

// With no release tree (a bare client), the harnesses are the built-in table's: a document's root harness reads
// as on the box, and validation takes it.
func TestABareClientReadsTheHarnessAsTheBoxDoes(t *testing.T) {
	old := harnessLoader.load
	t.Cleanup(func() { SetHarnessLoader(old) })
	saved := extraReleaseDirs
	t.Cleanup(func() { extraReleaseDirs = saved })
	extraReleaseDirs = []string{t.TempDir()} // a key of its own in the set cache
	SetHarnessLoader(func(string) HarnessSet { return HarnessSet{} })
	if got := HarnessIDs(); !slices.Equal(got, []string{"claude-code", "opencode"}) || !IsHarness("claude-code") {
		t.Fatalf("a bare client's harnesses: %v", got)
	}
	doc, err := ParseDoc([]byte(`{"schema_version": 4, "harness": "claude-code", "extensions": {"claude-code": {}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := HarnessIn(doc); got != "claude-code" {
		t.Errorf("the document's harness on a bare client: %q", got)
	}
	if got := DefaultProvider([]byte(`{"harness": "opencode", "extensions": {"opencode": {"models": {"default": "acme/big"}}}}`)); got != "acme" {
		t.Errorf("the default provider: %q", got)
	}
}
