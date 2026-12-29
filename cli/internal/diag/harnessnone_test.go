package diag

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// A box with no extension has no harness, so no harness server password: the doctor shows no server
// credential row, where it failed on the default harness's credential that no install generated.
func TestTheDoctorOnABoxWithNoExtensionHasNoServerCredentialRow(t *testing.T) {
	const bare = `{"schema_version":4,"admin_user":"tester","repos":[],"mentions":{"prefix":"/abox"},` +
		`"limits":{"max_fix_loops":2,"max_cost_per_run_usd":2,"max_cost_per_day_usd":15},"extensions":{}}` + "\n"
	w := newPhase2World(t)
	w.write("etc/abox/config.json", bare, 0o644)
	w.write("home/tester/.abox/config.json", bare, 0o600)
	for _, unit := range []string{"abox-opencode.service", "abox-hindsight.service"} {
		_ = os.Remove(filepath.Join(w.p.Systemd, unit))
	}
	// what the opencode extension's install generates: a box that never installed it has none
	_ = os.Remove(filepath.Join(w.p.Credstore, box.CredentialFile("opencode_server_password")))
	_ = os.RemoveAll(filepath.Join(w.root, "etc", "abox", "opencode"))
	w.writeManifest()
	for _, c := range w.d.Run().Checks {
		if c.Name == "server credential" {
			t.Errorf("a server credential row on a box with no harness: %s", showChecks([]Check{c}))
		}
	}
}
