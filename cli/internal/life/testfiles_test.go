package life

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// exit is a fake tool's result: failed or not.
func exit(failed bool) sys.Result {
	if failed {
		return sys.Result{ExitCode: 1}
	}
	return sys.Result{}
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

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
