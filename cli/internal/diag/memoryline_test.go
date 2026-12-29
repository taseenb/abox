package diag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

func blockLines(t *testing.T, doc string, cat ext.Catalog) []HarnessBlockLine {
	t.Helper()
	d, err := box.ParseDoc([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	return HarnessBlockLines(box.ConfigFrom(d), cat)
}

// An installed extension with a harness it has no block for is a warning line, named by its manifest's name; Memory's
// words are the rule's output for Memory.
func TestMemoryIsNotWiredForClaudeCode(t *testing.T) {
	cat := ext.Catalog{"hindsight": {ID: "hindsight", Name: "Memory", Harness: map[string]*ext.HarnessBlock{"opencode": {}}}}
	got := blockLines(t, `{"extensions":{"claude-code":{},"hindsight":{}}}`, cat)
	want := "Memory is not wired for claude-code, so the agents run without it. The Memory extension has no block for that harness"
	if len(got) != 1 || got[0].Name != "Memory" || got[0].Text != want {
		t.Fatalf("claude-code + hindsight: %+v", got)
	}
	for _, doc := range []string{`{"extensions":{"opencode":{},"hindsight":{}}}`, `{"extensions":{"claude-code":{}}}`} {
		if got := blockLines(t, doc, cat); len(got) != 0 {
			t.Fatalf("%s: no warning expected: %+v", doc, got)
		}
	}
}

// The rule is every installed manifest's with harness blocks: a second such extension gets its own line, an
// extension with no blocks and one not installed get none.
func TestEveryExtensionWithHarnessBlocksIsChecked(t *testing.T) {
	only := map[string]*ext.HarnessBlock{"opencode": {}}
	cat := ext.Catalog{
		"hindsight": {ID: "hindsight", Name: "Memory", Harness: only},
		"notes":     {ID: "notes", Name: "Notes", Harness: only},
		"plain":     {ID: "plain", Name: "Plain"},
		"absent":    {ID: "absent", Name: "Absent", Harness: only},
	}
	got := blockLines(t, `{"extensions":{"claude-code":{},"hindsight":{},"notes":{},"plain":{}}}`, cat)
	if len(got) != 2 || got[0].Name != "Memory" || got[1].Name != "Notes" ||
		got[1].Text != "Notes is not wired for claude-code, so the agents run without it. The Notes extension has no block for that harness" {
		t.Fatalf("lines: %+v", got)
	}
}

// The release's Memory gives both harnesses a block, so neither has the warning.
func TestMemoryIsWiredForBothHarnesses(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "extensions", "hindsight", ext.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	memory, err := ext.Parse(data, "hindsight")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"opencode", "claude-code"} {
		if got := blockLines(t, `{"extensions":{"`+h+`":{},"hindsight":{}}}`, ext.Catalog{"hindsight": memory}); len(got) != 0 {
			t.Errorf("%s: %+v", h, got)
		}
	}
}

// With two harnesses, each one an extension has no block for gets its line, the default's first: an extension wired
// to the default alone is said for the other harness only.
func TestEveryHarnessOfTheConfigurationIsChecked(t *testing.T) {
	cat := ext.Catalog{"hindsight": {ID: "hindsight", Name: "Memory", Harness: map[string]*ext.HarnessBlock{"opencode": {}}}}
	for _, id := range []string{"opencode", "claude-code"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "extensions", id, ext.ManifestFile))
		if err != nil {
			t.Fatal(err)
		}
		if cat[id], err = ext.Parse(data, id); err != nil {
			t.Fatal(err)
		}
		cat[id].Origin = ext.OriginAbox
	}
	got := blockLines(t, `{"harness":"opencode","extensions":{"opencode":{},"claude-code":{},"hindsight":{}}}`, cat)
	if len(got) != 1 || !strings.HasPrefix(got[0].Text, "Memory is not wired for claude-code,") {
		t.Fatalf("opencode the default: %+v", got)
	}
	cat["hindsight"].Harness = map[string]*ext.HarnessBlock{"other": {}}
	got = blockLines(t, `{"harness":"claude-code","extensions":{"opencode":{},"claude-code":{},"hindsight":{}}}`, cat)
	if len(got) != 2 || !strings.Contains(got[0].Text, " for claude-code,") || !strings.Contains(got[1].Text, " for opencode,") {
		t.Fatalf("neither wired: %+v", got)
	}
}
