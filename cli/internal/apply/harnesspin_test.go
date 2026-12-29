package apply

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The harness pins: what the core writes and decides for a harness, byte for byte; changes are re-recorded on purpose
// with ABOX_GOLDEN_UPDATE=1 (cli/testdata/golden/harness-pin/).

func pinGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join(repo(t), "cli", "testdata", "golden", "harness-pin", name)
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		clitest.Seen(t, path)
		return
	}
	want, err := clitest.ReadGolden(t, path)
	if err != nil {
		t.Fatalf("%v (ABOX_GOLDEN_UPDATE=1 writes it)", err)
	}
	if string(want) != got {
		t.Errorf("%s (ABOX_GOLDEN_UPDATE=1 writes it):\n%s", name, lineDiff(string(want), got))
	}
}

var pinHarnesses = []struct {
	h    clitest.HarnessFixture
	unit string
}{
	{clitest.ReleaseHarness("opencode"), "abox-opencode.service"},
	{clitest.ReleaseHarness("claude-code"), "abox-claude-code.service"},
	{clitest.StubH, "abox-stubharness-agent.service"},
}

// Each harness's units as its manifest renders them, and the core's units with their restart and reload inputs.
func TestTheHarnessUnitsArePinned(t *testing.T) {
	limits := box.UnitLimits{ServerMemory: "6G", ServerCPU: "300%", ServerTasks: "1024"}
	for _, c := range pinHarnesses {
		data, err := os.ReadFile(filepath.Join(repo(t), filepath.FromSlash(c.h.Manifest)))
		if err != nil {
			t.Fatal(err)
		}
		m, err := ext.Parse(data, c.h.ID)
		if err != nil {
			t.Fatal(err)
		}
		m.Origin, m.Dir = ext.OriginAbox, "/opt/abox/extensions/"+c.h.ID
		units, err := m.RenderAll(ext.RenderInput{Values: ext.Values{Home: "/home/abox-agent", UID: "1002"}, Tree: "/opt/abox",
			Credstore: "/etc/credstore.encrypted", Agents: ext.AgentsAccount{User: "abox-agent", Group: "abox-agent",
				Env: map[string]string{"EXT_X": "1"}, AdminHome: "/home/abox", DevHome: "/home/abox-dev", Limits: limits, ProviderEnv: "/etc/abox/provider-env", HarnessPort: 49380},
			Sealed: func(string) bool { return true }, HarnessKeys: []string{"provider_deepseek"}})
		if err != nil {
			t.Fatalf("%s: %v", c.h.ID, err)
		}
		if _, ok := units[c.unit]; !ok {
			t.Errorf("%s: no %s among its units", c.h.ID, c.unit)
		}
		var b strings.Builder
		for _, name := range slices.Sorted(maps.Keys(units)) {
			fmt.Fprintf(&b, "## %s\n%s", name, units[name])
		}
		pinGolden(t, c.h.ID+"/units.txt", b.String())

		root := t.TempDir()
		clitest.ActiveHarness(t, root, c.h, c.unit)
		p, err := box.PathsFromEnv(func(k string) string { return map[string]string{"ABOX_ROOT": root}[k] }, nil)
		if err != nil {
			t.Fatal(err)
		}
		u := &Units{Box: &Box{S: sys.Session{FS: sys.OSFS{NoSync: true}}, P: p}}
		if c.h.ID == "opencode" {
			recordOCRestart(t, u.Box)
		}
		var core strings.Builder
		for _, cu := range u.coreUnits() {
			fmt.Fprintf(&core, "%s reloads=%v runs_use=%v\n  restart: %s\n  reload: %s\n", cu.Unit, cu.Reloads, cu.RunsUse,
				strings.Join(cu.RestartInputs, " "), strings.Join(cu.ReloadInputs, " "))
		}
		fmt.Fprintf(&core, "serves the port: %v\n", HarnessServesPort(u.S.FS, p))
		pinGolden(t, c.h.ID+"/core-units.txt", core.String())
	}
}

// `apply --plan --json` adding an extension with an OpenCode plugin: the plan's units and extension changes (the
// engine's answer stubbed).
func TestThePlanOfAnExtensionsPluginIsPinned(t *testing.T) {
	w, f := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	checksPass(f)
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"runner", "config", "systemd", "web"} { // the tree beside the extensions, read only
		if err := os.Symlink(filepath.Join(repo(t), d), filepath.Join(src, d)); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"opencode", "github"} {
		if err := sys.CopyTree(filepath.Join(repo(t), "extensions", id), filepath.Join(src, "extensions", id)); err != nil {
			t.Fatal(err)
		}
	}
	manifest := `{"id": "ext-oc", "name": "Ext OC", "version": "1.0.0",
  "description": "gives OpenCode a plugin", "icon": "icon.png",
  "harness": {"opencode": {"plugins": [{"name": "ext-oc", "url": "https://registry.test/ext-oc-1.0.0.tgz",
    "sha256": "` + strings.Repeat("a", 64) + `", "dir": "~/.ext-oc/runtime", "entry": "index.js"}]}}}
`
	writeFile(t, filepath.Join(src, "extensions", "ext-oc", ext.ManifestFile), manifest)
	writeFile(t, filepath.Join(src, "extensions", "ext-oc", "icon.png"), string(ext.PlaceholderIcon()))
	w.b.Src = src
	w.b.ExtensionsPlan = func(cfg *box.Config) ([]ext.Change, []string) {
		if !slices.ContainsFunc(cfg.Extensions, func(e box.Named[any]) bool { return e.ID == "ext-oc" }) {
			return []ext.Change{}, nil
		}
		return []ext.Change{{ID: "ext-oc", Action: ext.ActionInstall, Version: "1.0.0", Lines: []string{}}}, nil
	}
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	for _, u := range []string{serverUnit, agentUnit} {
		writeFile(t, filepath.Join(w.b.P.Systemd, u), "unit\n")
	}
	deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
	source := filepath.Join(w.root, "admin.json")
	data := strings.Replace(string(deployed), `"extensions": {`, `"extensions": {"ext-oc": {}, `, 1)
	writeFile(t, source, data)
	p := w.b.PlanFor(source)
	out, err := json.MarshalIndent(struct {
		Valid      bool         `json:"valid"`
		Problems   any          `json:"problems"`
		Harness    PlanHarness  `json:"harness"`
		Units      []UnitAction `json:"units"`
		Extensions []ext.Change `json:"extensions"`
		Errors     []string     `json:"extension_errors,omitempty"`
	}{p.Valid, p.Problems, p.Harness, p.Units, p.Extensions, p.ExtensionErrors}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Valid || len(p.Extensions) == 0 {
		t.Errorf("the plan is not one of an added extension: %s", out)
	}
	norm := strings.NewReplacer(src, "<SRC>", w.root, "<ROOT>").Replace(string(out))
	pinGolden(t, "plan-extension-plugin.json", norm+"\n")
}
