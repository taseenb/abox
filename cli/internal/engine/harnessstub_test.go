package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// writeHarnessStub writes an opencode extension declaring only the models option, for a catalog without a harness.
func writeHarnessStub(t *testing.T, catalog string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "extensions", "opencode", ext.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	var real struct {
		Options map[string]any `json:"options"`
	}
	if err := json.Unmarshal(data, &real); err != nil {
		t.Fatal(err)
	}
	stub, _ := json.Marshal(map[string]any{"id": "opencode", "version": "1.0.0", "name": "OpenCode",
		"description": "The harness's model choice, for a test catalog.", "icon": "icon.png", "options": map[string]any{"models": real.Options["models"]}})
	writeTestFile(t, filepath.Join(catalog, "opencode", ext.ManifestFile), string(stub), 0o644)
	writeIcon(t, filepath.Join(catalog, "opencode"))
}
