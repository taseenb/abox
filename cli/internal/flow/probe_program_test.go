package flow

import (
	"os"
	"path/filepath"
	"testing"
)

// A probe unit has a private /tmp, so it runs the installed copy when that is this same build.
func TestTheProbeRunsABinaryTheUnitCanSee(t *testing.T) {
	e := testEnv(t.TempDir())
	p := testPaths(t, e)
	staged := filepath.Join(t.TempDir(), "abox-src.X", "dist", "abox_9.9.9_linux_amd64")
	installed := filepath.Join(p.Bin, "abox")
	for _, f := range []string{staged, installed} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("the same build"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.Executable = func() (string, error) { return staged, nil }
	if got := e.ProbeProgram(p); got != installed {
		t.Errorf("the installed copy of this build: %s", got)
	}
	if err := os.WriteFile(installed, []byte("another build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := e.ProbeProgram(p); got != staged {
		t.Errorf("another installed build: %s", got)
	}
	_ = os.Remove(installed)
	if got := e.ProbeProgram(p); got != staged {
		t.Errorf("nothing installed: %s", got)
	}
}
