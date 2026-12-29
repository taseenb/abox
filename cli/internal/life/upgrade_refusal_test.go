package life

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

func TestTheUpgradesRefusalNamesEachExtensionAndItsRule(t *testing.T) {
	two := outsideRefusal("1.2.3", []ext.Validation{{ID: "a", Version: "1.0.0", Problems: []string{"a: rule one", "a: rule two"}},
		{ID: "b", Version: "2.0.0"}})
	const want = "outside extensions a 1.0.0, b 2.0.0 do not pass abox 1.2.3's checks (a: rule one). Nothing was changed. Update each to a " +
		"version that passes with sudo abox ext update ID --ref REF, or remove each with sudo abox ext remove ID. Or " +
		"upgrade to a release that supports them"
	if two.Error() != want {
		t.Errorf("two:\n%s\nwant\n%s", two, want)
	}
	const general = "an outside extension does not pass abox 1.2.3's checks. Nothing was changed. Update it with sudo abox " +
		"ext update ID, or remove it with sudo abox ext remove ID. Or upgrade to a release that supports it"
	if none := outsideRefusal("1.2.3", nil); none.Error() != general {
		t.Errorf("none: %s", none)
	}
}

func TestTheUpgradeResetsTheHelpersFailedInstances(t *testing.T) {
	b := newUpgradeBox(t)
	dir := filepath.Join(b.u.SnapshotRoot(), "s")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "snapshot.json"), []byte(`{"active_units":[]}`), 0o600)
	b.u.S.Getenv = env(map[string]string{"ABOX_TEST": "1"}) // no wait for a server
	b.run.On("systemctl")
	if err := b.u.start(dir); err != nil {
		t.Fatal(err)
	}
	calls := b.run.Calls()
	if at := slices.Index(calls, "systemctl reset-failed abox-admin@*"); at < 0 || at != len(calls)-1 {
		t.Errorf("no reset of the helper's instances at the end: %q", calls)
	}
}
