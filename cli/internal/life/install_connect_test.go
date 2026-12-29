package life

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

const forgeOpSealed = `{"id": "forge", "version": "1.0.0", "name": "Forge", "description": "d",
  "options": {"auth": {"type": "string", "enum": ["app", "token"], "default": "app", "description": "d"}},
  "ops": {"set_app": {"summary": "s", "run": ["/bin/forge-app"]}, "set_token": {"summary": "s", "run": ["/bin/forge-token"]},
    "test": {"summary": "Test its credentials", "run": ["/bin/forge-test"], "credentials": ["forge_token", "forge_app_key"]}},
  "credentials": {
    "forge_token": {"supplied": true, "set_by": "set_token", "when": {"auth": "token"}},
    "forge_app_key": {"supplied": true, "set_by": "set_app", "when": {"auth": "app"}}}}`

// An extension whose credentials its own ops seal, the one its mode uses not sealed (none, or only the other mode's),
// is not connected yet: its test is not run and the line names the command that connects it, not a refusal. With the
// mode's credential sealed, a refusal is still one.
func TestTheInstallSaysAnExtensionNotConnectedYetIsNotARefusal(t *testing.T) {
	for _, c := range []struct {
		name, sealed, line string
		tested             bool
	}{
		{"nothing sealed", "", "Forge: not connected yet. Run sudo abox ext op forge set_app", false},
		{"only the token, in App mode", "forge_token", "Forge: not connected yet. Run sudo abox ext op forge set_app", false},
		{"the App's key, refused", "forge_app_key", "Credential check: forge's credentials did not pass. See why with sudo abox auth test forge. Replace them with sudo abox ext op forge set_app", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			in, run, _ := installWorld(t)
			in.Src = repoRoot(t)
			writeOutside(t, in.p, "forge", map[string][]byte{"extension.json": []byte(forgeOpSealed)})
			inst := initInstance(t, in.S, in.p, "tester", "/home/tester")
			recordIn(t, inst, func(m *box.Instance) {})
			data, _ := os.ReadFile(in.p.Instance)
			manifest := strings.Replace(string(data), `"schema_version": 1,`, `"schema_version": 1, "extensions": {"forge":
  {"version": "1.0.0", "status": "installed", "v": 3, "origin": "outside", "manifest": `+forgeOpSealed+`}},`, 1)
			if err := os.WriteFile(in.p.Instance, []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
			if c.sealed != "" {
				path := (&sys.Credstore{FS: in.S.FS, Paths: in.p}).File(c.sealed)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("sealed"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before := len(run.Calls())
			run.On(filepath.Join(in.p.Bin, "abox"), "auth", "test", "forge").Exits(1)
			if err := in.validate(); err != nil {
				t.Fatal(err)
			}
			if tested := len(run.Calls()) != before; tested != c.tested {
				t.Errorf("tested %v: %q", tested, run.Calls())
			}
			if line, warn := in.validateSaid(); line != c.line || !warn {
				t.Errorf("the line %q (warning %v)", line, warn)
			}
		})
	}
}
