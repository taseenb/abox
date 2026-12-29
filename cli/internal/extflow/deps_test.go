package extflow

import (
	"os/exec"
	"strings"
	"testing"
)

// extflow is flows, never a face: nothing it builds on prints, prompts or exits as the CLI does.
func TestExtflowDoesNotBuildOnTheCLI(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if strings.HasSuffix(pkg, "/internal/cli") || strings.Contains(pkg, "/internal/cmds/") || strings.HasSuffix(pkg, "/internal/adminfiles") {
			t.Errorf("extflow builds on %s", pkg)
		}
	}
}
