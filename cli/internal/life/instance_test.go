package life

import (
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

const testInstallID = "0b1c2d3e-4f50-4a61-8b72-9c83d94ea5f6"

// initInstance writes a test world's manifest, as the install's first step does.
func initInstance(t *testing.T, s sys.Session, p box.Paths, admin, home string) *sys.InstanceFile {
	t.Helper()
	f := &sys.InstanceFile{FS: s.FS, Path: p.Instance}
	if err := f.Init(admin, home, stamp(s), func() (string, error) { return testInstallID, nil }); err != nil {
		t.Fatal(err)
	}
	return f
}

// recordIn changes a test world's manifest.
func recordIn(t *testing.T, f *sys.InstanceFile, change func(in *box.Instance)) {
	t.Helper()
	if err := f.Edit(func(in *box.Instance) error { change(in); return nil }); err != nil {
		t.Fatal(err)
	}
}

// testAccount: an account's record, as Ensure writes it.
func testAccount(t *testing.T, name, uid, group, home, marker string) box.InstanceAccount {
	t.Helper()
	a, err := box.NewInstanceAccount(name, uid, group, home, marker)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
