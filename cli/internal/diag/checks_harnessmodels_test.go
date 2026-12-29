package diag

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
)

// A harness installed besides the default gets its own model rows: no model warns that it runs nothing and
// names the model set that gives it one; a provider only it uses gets its key row (its sign-in when it has one);
// a model it cannot run fails, named with its id. With one harness, the rows are the default's alone.
func TestTheDoctorChecksTheOtherHarnesssModels(t *testing.T) {
	w := newDoctorWorld(t)
	one := showChecks(w.checkup((*Doctor).checkProviderCredentials).Checks)
	if strings.Contains(one, "claude-code") {
		t.Fatalf("one harness: %s", one)
	}
	two := func(claude string) []Check {
		t.Helper()
		w.writeManifest(`,"extensions":{"opencode":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("opencode"))) +
			`,"claude-code":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("claude-code"))) + `}`)
		w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"extensions": {`,
			`"harness": "opencode", "extensions": {"claude-code": `+claude+`,`, 1), 0o644)
		w.newDoctor()
		got := w.checkup((*Doctor).checkProviderCredentials).Checks
		if !strings.HasPrefix(showChecks(got), strings.TrimSuffix(one, "]")) {
			t.Errorf("the default's rows changed:\n got %s\nwant %s", showChecks(got), one)
		}
		var out []Check
		for _, c := range got {
			if strings.HasPrefix(c.Name, "claude-code ") || c.Name == "provider anthropic" {
				out = append(out, c)
			}
		}
		return out
	}

	got := two(`{}`)
	if len(got) != 1 || got[0].Name != "claude-code model" || got[0].Status != StatusWarn || got[0].Detail !=
		"Claude has no model, so it runs nothing. Set one with sudo abox model set --harness claude-code default <provider/model>" {
		t.Errorf("no model: %s", showChecks(got))
	}
	// a provider only it uses, with no key: its own sign-in (no owners asked)
	got = two(`{"models": {"default": "anthropic/claude-sonnet-5-5"}}`)
	if len(got) != 1 || got[0].Name != "provider anthropic" || got[0].Status != StatusOK || !strings.Contains(got[0].Detail, "sign-in") {
		t.Errorf("its sign-in: %s", showChecks(got))
	}
	got = two(`{"models": {"default": "deepseek/nope"}}`)
	if len(got) != 1 || got[0].Name != "claude-code model default" || got[0].Status != StatusFail ||
		!strings.HasPrefix(got[0].Detail, "deepseek/nope cannot run on Claude: ") {
		t.Errorf("a model it cannot run: %s", showChecks(got))
	}
}
