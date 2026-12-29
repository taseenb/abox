package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// A rendered file over harnessFileMax, or files over harnessRenderMax together, are refused before any write.
func TestARenderOverItsLimitsIsRefused(t *testing.T) {
	big := strings.Repeat("x", harnessFileMax+1)
	for name, r := range map[string]HarnessRender{
		"a file":      {Files: map[string]string{"a": big}},
		"a home file": {Home: map[string]string{"~/.opencode/a": big}},
		"the total": {Files: map[string]string{"a": big[:harnessFileMax], "b": big[:harnessFileMax]},
			Home: map[string]string{"c": "x"}},
	} {
		raw, _ := json.Marshal(r)
		if _, err := ParseHarnessRender(raw); err == nil || !strings.Contains(err.Error(), "more than") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := ParseHarnessRender([]byte(`{"files":{"a":"x"},"home":{},"problems":[],"notes":[]}`)); err != nil {
		t.Error(err)
	}
}

// The core asks the entry itself for its exports, so any form of render or smoke export is found.
func TestTheEntrysExportsAreAskedOfTheEntry(t *testing.T) {
	w := newWorld(t, `{"schema_version":4}`)
	w.b.S.Runner = sys.OSRunner{}
	for _, name := range []string{"render", "smoke"} {
		if ok, err := w.b.harnessExports("opencode", name); err != nil || !ok {
			t.Errorf("extensions/opencode/main.ts: no %s export found (%v)", name, err)
		}
	}
	tree := t.TempDir()
	extmain, err := os.ReadFile(filepath.Join(repo(t), "runner", "src", "extmain.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		"runner/src/extmain.ts":          string(extmain),
		"extensions/stubh/main.ts":       "export { renderAll as render } from \"./src/render.ts\";\nexport let smoke = () => ({ problems: [] });\n",
		"extensions/stubh/src/render.ts": "export function renderAll() { return { files: {} }; }\n",
		"extensions/none/main.ts":        "export const answer = 1;\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(tree, path)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tree, path), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w.b.Src = tree
	for _, c := range []struct {
		id, name string
		want     bool
	}{{"stubh", "render", true}, {"stubh", "smoke", true}, {"none", "render", false}, {"missing", "render", false}} {
		if ok, err := w.b.harnessExports(c.id, c.name); err != nil || ok != c.want {
			t.Errorf("%s's %s: %v %v, want %v", c.id, c.name, ok, err, c.want)
		}
	}
}
