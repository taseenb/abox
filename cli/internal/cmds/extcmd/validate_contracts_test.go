package extcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
)

// scaffold: ext init's provider of k, written to a temp folder, its provides renamed to as when as is not k.
func scaffold(t *testing.T, k, as string) (parent, dir string) {
	t.Helper()
	files, err := ext.Init{Provides: k}.Files("my-src", "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	parent = t.TempDir()
	dir = filepath.Join(parent, "my-src")
	for _, f := range files {
		data := f.Data
		if f.Path == ext.ManifestFile && as != k {
			data = []byte(strings.ReplaceAll(string(data), `"`+k+`"`, `"`+as+`"`))
		}
		path := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return parent, dir
}

// A provided contract that is not in the registry is refused with the registry's sentence, a new major included.
func TestValidateRefusesAnUnknownContract(t *testing.T) {
	// serial: it adds names to ext's contract cache (ext.MachineContracts), one unguarded map for the process
	for _, k := range []string{"nope@1", "trigger@2"} {
		parent, dir := scaffold(t, "trigger@1", k)
		code, out, _ := validateRun(t, parent, dir)
		if want := "provides: " + k + " is not one of abox's contracts (no contracts/" + k + " in its registry)"; code != 1 || !strings.Contains(out, want) {
			t.Errorf("%s: exit %d, %q, want %q", k, code, out, want)
		}
	}
}

// On a bare client, which has no release tree, --show takes a contract's risk from the binary's own copies.
func TestValidateShowOnABareClientHasTheContractsRisk(t *testing.T) {
	prev := engine.ContractRegistry
	engine.ContractRegistry = func(string) string { return filepath.Join(t.TempDir(), "none") }
	t.Cleanup(func() { engine.ContractRegistry = prev })
	for k, want := range map[string]string{"trigger@1": "can start agent runs", "repo-host@1": "holds code-host credentials"} {
		parent, dir := scaffold(t, k, k)
		code, out, errs := validateRun(t, parent, "--show", dir)
		if code != 0 || !strings.Contains(out, "Risk     elevated") || !strings.Contains(out, want) {
			t.Errorf("%s: exit %d, %q\n%s", k, code, errs, out)
		}
	}
}
