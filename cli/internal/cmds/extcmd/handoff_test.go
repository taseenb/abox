package extcmd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
)

// A hand-off op does not run from a terminal: ext op names the extension's setup when one of its steps hands off to
// that op (it asks the args, then opens the web's form), else abox web on the op's form.
func TestExtOpOfAHandoffNamesWhereItRuns(t *testing.T) {
	t.Parallel()
	root := func(h *clitest.Harness) { h.Env.IsRoot = func() bool { return true } }
	w := newWorld(t)
	w.state = `{` + acmeInstalled(t) + `}`
	code, _, errOut := w.run(root, "ext", "op", "acme", "app_begin")
	if code != 2 || !strings.Contains(errOut, "acme.app_begin opens a form in a browser. Run sudo abox acme setup\n") {
		t.Errorf("with a setup: exit %d %q", code, errOut)
	}

	data, err := os.ReadFile("../../extsetup/testdata/acme/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	delete(m, "setup")
	delete(m["commands"].(map[string]any)["verbs"].(map[string]any), "setup")
	plain, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	w = newWorld(t)
	w.state = `{"acme": {"v": 3, "origin": "outside", "version": "1.0.0", "options_hash": "sha256:x", "status": "installed", "manifest": ` + string(plain) + `}}`
	code, _, errOut = w.run(root, "ext", "op", "acme", "app_begin")
	if code != 2 || !strings.Contains(errOut, "acme.app_begin opens a form in a browser. Run sudo abox web --open '/config/extensions?op=acme.app_begin'\n") {
		t.Errorf("without a setup: exit %d %q", code, errOut)
	}
}
