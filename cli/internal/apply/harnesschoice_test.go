package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The installer renders agentd's and the web's units before the configuration is deployed: with its
// chosen harness (UseHarness) they are the units the deployed configuration renders, so the configuration's deploy does
// not rewrite agentd's unit (a restart instead of a reload) and the web's is not left without the harness until the
// next render (a doctor --fix, an upgrade, a repair). A deployed configuration is the truth once it exists.
func TestTheInstallersHarnessRendersTheUnitsBeforeTheConfiguration(t *testing.T) {
	const named = `{"schema_version": 4, "extensions": {"opencode": {}}}`
	const bare = `{"schema_version": 4, "extensions": {}}`
	w := newWorld(t, named)
	render := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, name := range []string{"abox-agentd.service", "abox-web.service"} {
			got, err := w.b.RenderUnit(filepath.Join(repo(t), "systemd", name))
			if err != nil {
				t.Fatal(err)
			}
			out[name] = string(got)
		}
		return out
	}
	deployed := render()
	for name, body := range deployed {
		if !strings.Contains(body, "Environment=ABOX_HARNESS=opencode\n") || !strings.Contains(body, "Environment=ABOX_HARNESS_UNIT=abox-opencode.service\n") {
			t.Fatalf("%s with a configuration naming opencode names no harness:\n%s", name, body)
		}
	}
	if err := os.Remove(w.b.P.ConfigDeployed); err != nil {
		t.Fatal(err)
	}
	// nothing deployed and no choice: none (no harness is a state)
	for name, body := range render() {
		if !strings.Contains(body, "Environment=ABOX_HARNESS=\n") {
			t.Errorf("%s with no configuration and no choice names a harness:\n%s", name, body)
		}
	}
	w.b.UseHarness("opencode")
	if unit := w.b.HarnessUnit(); unit != "abox-opencode.service" {
		t.Errorf("the harness unit before the configuration: %q, want abox-opencode.service", unit)
	}
	for name, body := range render() {
		if body != deployed[name] {
			t.Errorf("%s before the configuration, with the installer's opencode, is not the deployed configuration's:\n%s\nwant:\n%s", name, body, deployed[name])
		}
	}
	// --harness none: none before the configuration too
	w.b.UseHarness("")
	for name, body := range render() {
		if !strings.Contains(body, "Environment=ABOX_HARNESS=\n") {
			t.Errorf("%s with the installer's none names a harness:\n%s", name, body)
		}
	}
	// once a configuration is deployed it decides: one naming none renders none, whatever the installer chose
	w.b.UseHarness("opencode")
	if err := os.WriteFile(w.b.P.ConfigDeployed, []byte(bare), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, body := range render() {
		if !strings.Contains(body, "Environment=ABOX_HARNESS=\n") {
			t.Errorf("%s with a deployed configuration naming none names the installer's harness:\n%s", name, body)
		}
	}
	if unit := w.b.HarnessUnit(); unit != "" {
		t.Errorf("the harness unit with a deployed configuration naming none: %q", unit)
	}
}
