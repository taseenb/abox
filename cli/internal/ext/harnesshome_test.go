package ext

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Each release harness is denied the other's own paths in the home: its reserved home, its data folders and its Memory
// plugin's folder; never its own, the home itself or the Memory file both harnesses share.
func TestEachHarnessIsDeniedTheOthersOwnPaths(t *testing.T) {
	cat, problems := Load(sys.OSFS{NoSync: true}, "../../../extensions", OriginAbox)
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	claude, opencode := cat.HarnessHome("claude-code"), cat.HarnessHome("opencode")
	for _, c := range []struct {
		id         string
		own, other []string
		memory     string
	}{
		{"opencode", opencode, claude, "~/.hindsight/claude-code"},
		{"claude-code", claude, opencode, "~/.hindsight/coding-agents"},
	} {
		hidden := cat.HiddenFrom(c.id)
		for _, p := range append(slices.Clone(c.other), c.memory) {
			if !slices.ContainsFunc(hidden, func(h string) bool { return homeWithin(p, h) }) {
				t.Errorf("%s may read %s: %v", c.id, p, hidden)
			}
		}
		for _, p := range hidden {
			if slices.ContainsFunc(c.own, func(o string) bool { return homeWithin(o, p) || homeWithin(p, o) }) ||
				p == "~/.hindsight/coding-agent.json" || !strings.HasPrefix(p, "~/.") {
				t.Errorf("%s is denied %s", c.id, p)
			}
		}
	}
	if !slices.Contains(claude, "~/.claude") || slices.Contains(claude, "~/.claude/projects") {
		t.Errorf("claude-code's own paths, outermost: %v", claude)
	}
	if got := HomePaths("/home/a", []string{"~/.claude", "~/.local/share/x"}); strings.Join(got, " ") != "/home/a/.claude /home/a/.local/share/x" {
		t.Errorf("HomePaths: %v", got)
	}
	if cat.HarnessHome("hindsight") != nil {
		t.Error("an extension that is no harness keeps paths")
	}

	// Another harness's path within one's own, or holding it, is never denied to it (its own files would go)
	opencode = cat.HarnessHome("opencode")
	m, data := *cat["claude-code"], Data{}
	if m.Data != nil {
		data = *m.Data
	}
	data.Dirs = append(slices.Clone(data.Dirs), opencode[0]+"/shared")
	m.Data = &data
	nested := Catalog{}
	maps.Copy(nested, cat)
	nested["claude-code"] = &m
	if !slices.Contains(nested.HarnessHome("claude-code"), opencode[0]+"/shared") {
		t.Fatalf("claude-code's own: %v", nested.HarnessHome("claude-code"))
	}
	if hidden := nested.HiddenFrom("opencode"); slices.ContainsFunc(hidden, func(h string) bool {
		return homeWithin(h, opencode[0]) || homeWithin(opencode[0], h)
	}) {
		t.Errorf("opencode is denied a path within its own %s: %v", opencode[0], hidden)
	}
}

// Each release harness's units are denied the other's runtime folder, never their own; the credentials' folders are
// box.CredentialsWall's (TestEachHarnessUnitIsDeniedTheOthersFiles).
func TestEachHarnessIsDeniedTheOthersRunFolders(t *testing.T) {
	cat, problems := Load(sys.OSFS{NoSync: true}, "../../../extensions", OriginAbox)
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	for id, want := range map[string]string{
		"opencode":    "/r/run/claude-code",
		"claude-code": "/r/run/opencode",
	} {
		if got := strings.Join(cat.HiddenRun("/r", id), " "); got != want {
			t.Errorf("%s is denied %s, want %s", id, got, want)
		}
	}
}

// The folders made before a harness's unit starts: every release harness's own paths but a file's.
func TestTheHiddenFoldersAreEveryHarnesssButFiles(t *testing.T) {
	cat, problems := Load(sys.OSFS{NoSync: true}, "../../../extensions", OriginAbox)
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	got := cat.HiddenFolders()
	for _, p := range []string{"~/.claude", "~/.config/opencode", "~/.local/share/abox/claude-code", "~/.hindsight/coding-agents"} {
		if !slices.Contains(got, p) {
			t.Errorf("%s is not made: %v", p, got)
		}
	}
	if slices.Contains(got, "~/.claude.json") || slices.Contains(got, "~/.claude/projects") {
		t.Errorf("a file or a path inside another: %v", got)
	}
}
