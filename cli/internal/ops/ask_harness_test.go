package ops

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/ext"
)

// With two harnesses installed, abox ask goes to the default harness only, with the default's abox model: the other harness's socket is never asked and its models are never used; when the default changes, the
// question follows it.
func TestAboxAskUsesTheDefaultHarness(t *testing.T) {
	t.Parallel()
	w := newCredWorld(t)
	clitest.TwoHarnesses(t, w.root, clitest.ReleaseHarness("opencode"), clitest.ReleaseHarness("claude-code"))
	deploy := func(def string) {
		t.Helper()
		text := `{"schema_version": 4, "harness": "` + def + `", "repos": [], "extensions": {
  "claude-code": {"models": {"default": "anthropic/claude-sonnet-5-5", "abox": "anthropic/claude-haiku-5-5"}},
  "opencode": {"models": {"default": "acme/big", "abox": "acme/small"}}}}` + "\n"
		if err := os.WriteFile(w.d.P.ConfigDeployed, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	opencode, claude := &askHarness{status: 200, body: answered}, &askHarness{status: 200, body: answered}
	short := contracttest.ShortDir(t)
	contracttest.Serve(t, filepath.Join(short, "opencode.sock"), opencode)
	contracttest.Serve(t, filepath.Join(short, "claude-code.sock"), claude)
	folder := w.d.P.Root + ext.SvcFolder(ext.HarnessContract)
	if err := os.MkdirAll(filepath.Dir(folder), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(short, folder); err != nil {
		t.Fatal(err)
	}

	deploy("opencode")
	if a, line := w.askWhole(`{"question":"q"}`); !a.OK {
		t.Fatal(line)
	}
	if len(opencode.asked) != 1 || opencode.asked[0].Model != "acme/small" || len(claude.asked) != 0 {
		t.Fatalf("the default OpenCode: opencode %+v, claude %+v", opencode.asked, claude.asked)
	}

	deploy("claude-code")
	if a, line := w.askWhole(`{"question":"q"}`); !a.OK {
		t.Fatal(line)
	}
	if len(opencode.asked) != 1 || len(claude.asked) != 1 || claude.asked[0].Model != "anthropic/claude-haiku-5-5" {
		t.Fatalf("the default Claude: opencode %+v, claude %+v", opencode.asked, claude.asked)
	}
}
