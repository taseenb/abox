package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Each harness's unit reads the provider keys of its own models: the default's provider-env and keys, another harness's
// own provider-env and only its models' keys.
func TestEachHarnessUnitLoadsItsOwnModelsKeys(t *testing.T) {
	w := newExtWorld(t)
	writeTestFile(t, w.p.ConfigDeployed, `{"schema_version": 4, "harness": "opencode",
		"providers": {"alpha": {"env": ["ALPHA_KEY"]}, "beta": {"env": ["BETA_KEY"]}},
		"extensions": {"opencode": {"models": {"default": "alpha/m1"}}, "claude-code": {"models": {"default": "beta/m2"}}}}`, 0o644)
	for _, k := range []string{"provider_alpha", "provider_beta"} {
		writeTestFile(t, w.e.B.Store.File(k), "sealed", 0o600)
	}
	for _, c := range []struct{ id, env, key string }{
		{"opencode", box.ProviderEnvFile(w.p), "provider_alpha"},
		{"claude-code", box.HarnessProviderEnvFile(w.p, "claude-code"), "provider_beta"},
	} {
		data, err := os.ReadFile("../../../extensions/" + c.id + "/extension.json")
		if err != nil {
			t.Fatal(err)
		}
		m, err := ext.Parse(data, c.id)
		if err != nil {
			t.Fatal(err)
		}
		in, err := w.e.renderInput(m, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		if in.Agents.ProviderEnv != c.env || !slices.Equal(in.HarnessKeys, []string{c.key}) {
			t.Errorf("%s: provider-env %s, keys %v; want %s, [%s]", c.id, in.Agents.ProviderEnv, in.HarnessKeys, c.env, c.key)
		}
	}
}

// Each harness's unit is denied the other harness's own paths in the agents' home and its credentials and runtime
// folders, whatever is installed; the release's every harness's folders are made before a unit is written (a unit hides
// only what is there when it starts), never a file.
func TestEachHarnessUnitIsDeniedTheOthersFiles(t *testing.T) {
	w := newExtWorld(t)
	cat, problems := apply.CatalogAt(sys.OSFS{NoSync: true}, filepath.Join(repoRoot(t), "extensions"), w.p)
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	w.e.Cat = cat
	home, run := w.e.agentsAccount().Home, w.p.Root+"/run"
	for id, want := range map[string][]string{
		"opencode": {home + "/.claude", home + "/.claude.json", home + "/.hindsight/claude-code", run + "/claude-code"},
		"claude-code": {home + "/.config/opencode", home + "/.local/share/abox/opencode", home + "/.hindsight/coding-agents",
			run + "/opencode"},
	} {
		for _, p := range []string{home + "/.claude", home + "/.hindsight/coding-agents"} {
			_ = os.RemoveAll(p)
		}
		in, err := w.e.renderInput(cat[id], nil, true)
		if err != nil {
			t.Fatal(err)
		}
		units, err := cat[id].RenderAll(in)
		if err != nil {
			t.Fatal(err)
		}
		unit := units[ext.HarnessUnit(cat[id])]
		for _, p := range want {
			if !strings.Contains(unit, "\nInaccessiblePaths=-"+p+"\n") {
				t.Errorf("%s may read %s:\n%s", id, p, unit)
			}
		}
		// the credentials' wall: an empty /run/credentials with only the unit's own folder bound back, so another
		// harness's folder that appears after this unit started is never in sight
		own := ext.HarnessUnit(cat[id])
		if !strings.Contains(unit, "\nTemporaryFileSystem="+run+"/credentials:ro\nBindReadOnlyPaths=-"+run+"/credentials/"+own+"\n") ||
			strings.Contains(unit, "InaccessiblePaths=-"+run+"/credentials") {
			t.Errorf("%s does not wall the credentials' folders to its own (%s):\n%s", id, own, unit)
		}
		if strings.Contains(unit, "InaccessiblePaths=-"+home+"\n") || strings.Contains(unit, "InaccessiblePaths=-"+home+"/.hindsight\n") {
			t.Errorf("%s is denied its home or Memory's file:\n%s", id, unit)
		}
		for _, p := range []string{home + "/.claude", home + "/.hindsight/claude-code", home + "/.local/share/abox/opencode",
			home + "/.hindsight/coding-agents", home + "/.local/state/opencode"} {
			if info, err := os.Stat(p); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
				t.Errorf("%s: %s is not a 0700 folder before the unit (%v)", id, p, err)
			}
		}
		if _, err := os.Lstat(home + "/.claude.json"); err == nil {
			t.Errorf("%s: a file of a harness was made a folder", id)
		}
	}
}
