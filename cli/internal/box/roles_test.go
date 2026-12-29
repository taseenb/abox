package box

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// the explorer is a role: a model may be set for it (`abox model set --role explorer`), the tree ships its
// role file (read-only, as the reviewer), and OpenCode's agent front matter beside it is rendered into agents/explorer.md.
func TestTheExplorerIsARole(t *testing.T) {
	if !ValidRole("explorer") || ValidRole("explore") || ValidRole("judge") {
		t.Fatalf("ValidRole: explorer %v, explore %v, judge %v", ValidRole("explorer"), ValidRole("explore"), ValidRole("judge"))
	}
	if got := Roles[len(Roles)-1]; got != "explorer" {
		t.Errorf("the last role is %q: the run's roles come first", got)
	}
	repo := filepath.Join("..", "..", "..")
	for _, file := range []string{filepath.Join(RolesDir, "explorer.md"), "extensions/opencode/config/agents/explorer.md"} {
		data, err := os.ReadFile(filepath.Join(repo, file))
		if err != nil {
			t.Fatal(err)
		}
		front, _, ok := SplitFrontMatter(data)
		if !ok {
			t.Fatalf("%s has no front matter", file)
		}
		if file == filepath.Join(RolesDir, "explorer.md") && !strings.Contains(string(front), "tools: read") {
			t.Errorf("%s: the explorer's tools are read", file)
		}
	}
}
