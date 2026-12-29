package ext

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func harnessState(t *testing.T, records map[string]string) State {
	t.Helper()
	state := State{}
	for id, origin := range records {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "extensions", id, "extension.json"))
		if err != nil {
			t.Fatal(err)
		}
		state[id] = Installed{V: 3, Origin: origin, Version: "1.0.0", Status: StatusInstalled, Manifest: data}
	}
	return state
}

func harnessIDs(ms []*Manifest) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}

// The installed harnesses are the default first, then the rest by id, whichever is the default; an outside record never
// counts, whatever it provides.
func TestInstalledHarnessesAreTheDefaultFirstThenByID(t *testing.T) {
	both := harnessState(t, map[string]string{"opencode": OriginAbox, "claude-code": OriginAbox})
	for def, want := range map[string]string{"opencode": "opencode claude-code", "claude-code": "claude-code opencode",
		"": "claude-code opencode", "absent": "claude-code opencode"} {
		if got := harnessIDs(InstalledHarnesses(both, def)); strings.Join(got, " ") != want {
			t.Errorf("default %q: %v, want %s", def, got, want)
		}
	}
	outside := harnessState(t, map[string]string{"opencode": OriginAbox, "claude-code": OriginOutside})
	if got := harnessIDs(InstalledHarnesses(outside, "claude-code")); strings.Join(got, " ") != "opencode" {
		t.Errorf("an outside record counted: %v", got)
	}
	unsettled := harnessState(t, map[string]string{"opencode": OriginAbox, "claude-code": OriginAbox})
	i := unsettled["claude-code"]
	i.Status = "installing"
	unsettled["claude-code"] = i
	if got := harnessIDs(InstalledHarnesses(unsettled, "claude-code")); strings.Join(got, " ") != "opencode" {
		t.Errorf("an unsettled record counted: %v", got)
	}
}

// The active harness is the configured one when installed; else the one installed harness when there is exactly one;
// of two, neither stands in for an id naming neither.
func TestTheActiveHarnessOfTwoIsTheConfiguredOneOnly(t *testing.T) {
	both := harnessState(t, map[string]string{"opencode": OriginAbox, "claude-code": OriginAbox})
	for id, want := range map[string]string{"opencode": "opencode", "claude-code": "claude-code", "": "", "absent": ""} {
		got := ""
		if m := ActiveHarnessIn(both, id); m != nil {
			got = m.ID
		}
		if got != want {
			t.Errorf("two installed, configured %q: %q, want %q", id, got, want)
		}
	}
	one := harnessState(t, map[string]string{"opencode": OriginAbox})
	for _, id := range []string{"opencode", "claude-code", ""} {
		if m := ActiveHarnessIn(one, id); m == nil || m.ID != "opencode" {
			t.Errorf("one installed, configured %q: %v", id, m)
		}
	}
	if m := ActiveHarnessIn(harnessState(t, map[string]string{"claude-code": OriginOutside}), "claude-code"); m != nil {
		t.Errorf("an outside record is the harness: %s", m.ID)
	}
}
