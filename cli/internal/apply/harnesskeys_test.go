package apply

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
)

const twoModels = `{"schema_version": 4, "harness": "opencode",
	"providers": {"alpha": {"env": ["ALPHA_KEY"]}, "beta": {"env": ["BETA_KEY"]}},
	"extensions": {"opencode": {"models": {"default": "alpha/m1"}}, "claude-code": {"models": {"default": "beta/m2"}}}}`

// Each harness reads its own models' provider keys: provider-env holds the default's (agentd reads it too),
// provider-env.<id> another harness's; that harness's unit is a core unit of its own, last, restarted for its own
// provider-env and render once no run is on it (Harness); a harness the configuration no longer holds leaves its
// provider-env and record.
func TestEachHarnessHasItsOwnProviderEnv(t *testing.T) {
	w := newWorld(t, `{"schema_version":4}`, "provider_alpha", "provider_beta")
	clitest.TwoHarnesses(t, w.root, clitest.ReleaseHarness("opencode"), clitest.ReleaseHarness("claude-code"))
	writeFile(t, w.b.P.ConfigDeployed, twoModels)
	if err := w.b.writeProviderEnv(w.b.P.ConfigDeployed); err != nil {
		t.Fatal(err)
	}
	own := box.HarnessProviderEnvFile(w.b.P, "claude-code")
	for path, want := range map[string]string{box.ProviderEnvFile(w.b.P): "ALPHA_KEY provider_alpha\n", own: "BETA_KEY provider_beta\n"} {
		if got, _ := os.ReadFile(path); string(got) != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	if got := ProviderEnvFileAt(w.b.S.FS, w.b.P, "claude-code"); got != own {
		t.Errorf("claude-code's provider-env: %s", got)
	}
	if got := w.b.ProviderConfigOf("claude-code").Referenced(); strings.Join(got, " ") != "beta" {
		t.Errorf("claude-code's providers: %v", got)
	}
	units := (&Units{Box: w.b}).coreUnits()
	first, last := units[0], units[len(units)-1]
	if first.Unit != clitest.ReleaseUnit("opencode") || !first.RunsUse || last.Unit != clitest.ReleaseUnit("claude-code") ||
		last.RunsUse || last.Harness != "claude-code" || first.Harness != "" || last.RestartInputs[0] != ext.InputFile+"provider-env.claude-code" {
		t.Errorf("the core's units: %+v", units)
	}
	writeFile(t, w.b.P.ConfigDeployed, strings.Replace(twoModels, `, "claude-code": {"models": {"default": "beta/m2"}}`, "", 1))
	if err := w.b.writeProviderEnv(w.b.P.ConfigDeployed); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(own); !os.IsNotExist(err) {
		t.Errorf("the removed harness's provider-env stays: %v", err)
	}
	in, _ := box.LoadInstance(w.b.S.FS, w.b.P.Instance)
	if slices.ContainsFunc(in.Files, func(f box.InstanceFileRecord) bool { return f.Path == own }) {
		t.Error("its record stays")
	}
}
