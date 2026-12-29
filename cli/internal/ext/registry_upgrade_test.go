package ext

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/testhooks"
)

// An upgrade runs the new release's binary while the box's tree (/opt/abox) is still the old release's: the installer
// loads the new tree's catalog before it copies the new contracts/ in. The manifest checks read the binary's own
// registry (its copies, held equal to contracts/), never the box's folder. The lookup is read once a process, so the
// check runs in a fresh one whose box tree holds an older release's contract.json.
func TestTheManifestChecksReadTheBinarysRegistryNotTheBoxs(t *testing.T) {
	if os.Getenv("ABOX_TEST_REGISTRY_CHILD") == "1" {
		if _, err := MachineContracts()("agent-harness@1"); err != nil {
			os.Stdout.WriteString(err.Error())
			os.Exit(3)
		}
		os.Exit(0)
	}
	if !testhooks.On {
		t.Skip("the box's paths come from the environment only in the test build (aboxtesthooks)")
	}
	tree := filepath.Join(t.TempDir(), "opt", "abox")
	old := filepath.Join(tree, "contracts", "agent-harness@1")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	// no transport and no revision, which this release's contract.json requires
	older := `{"name": "agent-harness@1", "summary": "an older release's", "binding": "single", "provider_account": "agents",
  "operations": {"health": [["GET", "/health"]]}}`
	if err := os.WriteFile(filepath.Join(old, "contract.json"), []byte(older), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestTheManifestChecksReadTheBinarysRegistryNotTheBoxs$")
	cmd.Env = append(os.Environ(), "ABOX_TEST_REGISTRY_CHILD=1", "ABOX_TREE="+tree)
	if out, err := cmd.Output(); err != nil {
		t.Fatalf("on a box whose tree holds an older release's contracts, agent-harness@1 is not known: %v: %s", err, out)
	}
}
