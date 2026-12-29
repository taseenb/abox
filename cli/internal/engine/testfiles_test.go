package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

const testInstallID = "0b1c2d3e-4f50-4a61-8b72-9c83d94ea5f6"

// writeIcon writes abox's placeholder icon into an extension's folder, as the icon.png its manifest names.
func writeIcon(t *testing.T, dir string) {
	t.Helper()
	writeTestFile(t, filepath.Join(dir, "icon.png"), string(ext.PlaceholderIcon()), 0o644)
}

func writeTestFile(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// initInstance writes a test world's manifest, as the install's first step does.
func initInstance(t *testing.T, s sys.Session, p box.Paths, admin, home string) *sys.InstanceFile {
	t.Helper()
	f := &sys.InstanceFile{FS: s.FS, Path: p.Instance}
	stamp := s.Now().UTC().Format("2006-01-02T15:04:05Z")
	if err := f.Init(admin, home, stamp, func() (string, error) { return testInstallID, nil }); err != nil {
		t.Fatal(err)
	}
	return f
}
