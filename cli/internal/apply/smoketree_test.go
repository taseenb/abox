package apply

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// A staged release tree holds no runner modules or OpenCode binary, so the smoke uses the installed tree (else every
// upgrade was refused for a missing 'ajv').
func TestTheSmokeOfAStagedTreeUsesTheInstalledTreesRuntime(t *testing.T) {
	w, _ := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	staged := t.TempDir()
	entry, err := os.ReadFile(filepath.Join(repo(t), "extensions", "opencode", "main.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(staged, "extensions", "opencode"), filepath.Join(staged, "runner", "src"),
		filepath.Join(w.b.P.Tree, "runner", "node_modules")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(staged, "extensions", "opencode", "main.ts"), entry, 0o644); err != nil {
		t.Fatal(err)
	}
	w.b.Src = staged
	f := &systest.FakeRunner{}
	f.OnCmd(func(c sys.Cmd) bool { return len(c.Args) >= 3 && c.Args[1] == "exports" }).
		Responds(func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(`{"result":["render","smoke"]}`)} })
	var asked []byte
	f.OnCmd(func(c sys.Cmd) bool { return len(c.Args) >= 3 && c.Args[1] == "export" && c.Args[2] == "smoke" }).
		Responds(func(c sys.Cmd) sys.Result {
			asked, _ = io.ReadAll(c.Stdin)
			return sys.Result{Stdout: []byte(`{"result":{"problems":[],"notes":[]}}`)}
		})
	w.b.S.Runner = f
	if _, err := w.b.harnessSmoke("opencode", "/etc/abox/opencode", map[string]string{"opencode.jsonc": "{}"}, false); err != nil {
		t.Fatal(err)
	}
	var req harnessSmokeRequest
	if err := json.Unmarshal(asked, &req); err != nil || req.Tree != w.b.P.Tree {
		t.Fatalf("the smoke's tree: %q (%v), want the installed %q", req.Tree, err, w.b.P.Tree)
	}
	if err := os.MkdirAll(filepath.Join(staged, "runner", "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.b.calls = nil
	if _, err := w.b.harnessSmoke("opencode", "/etc/abox/opencode", map[string]string{"opencode.jsonc": "{}"}, false); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(asked, &req); err != nil || req.Tree != staged {
		t.Fatalf("the smoke's tree: %q (%v), want the release's own %q", req.Tree, err, staged)
	}
}
