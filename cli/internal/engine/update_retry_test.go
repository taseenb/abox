package engine

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// A retried update still drops what its starting manifest declared (kept as previous until the update completes).
func TestARetriedUpdateDropsWhatThePreviousManifestDeclared(t *testing.T) {
	w := newExtWorld(t)
	w.mustApply(w.desired(extTestConfig))
	data := filepath.Join(w.root, "var/lib/ext-test")
	writeTestFile(t, filepath.Join(data, "db"), "rows", 0o600)
	w.edit("ext-test", func(m map[string]any) {
		m["version"] = "1.1.0"
		delete(object(m, "credentials"), "ext_test_secret")
		object(m, "data")["dirs"] = []any{"~/.local/share/ext-test"}
	})
	w.pkgs.fail = true
	if err := w.e.Apply(w.desired(extTestConfig)); err == nil {
		t.Fatal("the update's failed hook was not an error")
	}
	inst := w.state()["ext-test"]
	if prev, err := ext.Parse(inst.Previous, ""); err != nil || prev.Version != "1.0.0" || inst.Status != ext.StatusFailed {
		t.Fatalf("the failed update's record: %s %v %s", inst.Previous, err, inst.Status)
	}
	if !w.e.B.Store.Has("ext_test_secret") {
		t.Fatal("the credential went before the update's drops")
	}
	changes, err := w.e.Plan(w.desired(extTestConfig))
	if err != nil || len(changes) != 1 {
		t.Fatalf("the retry's plan: %+v %v", changes, err)
	}
	for _, want := range []string{"- credential ext_test_secret",
		"= kept: data /var/lib/ext-test, no longer declared. Run sudo abox ext purge ext-test to delete it"} {
		if !slices.Contains(changes[0].Lines, want) {
			t.Errorf("the retry's plan has no %q: %q", want, changes[0].Lines)
		}
	}

	w.pkgs.fail = false
	w.mustApply(w.desired(extTestConfig))
	inst = w.state()["ext-test"]
	if w.e.B.Store.Has("ext_test_secret") || !w.e.B.Store.Has("ext_test_db") {
		t.Error("credentials: the dropped plain one goes, the one kept with the data stays")
	}
	if len(inst.Previous) != 0 || !slices.Equal(inst.Left().Dirs, []string{"/var/lib/ext-test"}) || len(inst.Left().Credentials) != 0 {
		t.Errorf("the completed update's record: previous %s, left %+v", inst.Previous, inst.Left())
	}
	if !strings.Contains(w.out.String(), "kept the data /var/lib/ext-test, because ext-test no longer declares it. Run sudo abox ext purge ext-test to delete it") ||
		!there(t, filepath.Join(data, "db")) {
		t.Errorf("the data folder is kept and said:\n%s", w.text())
	}

	w.edit("ext-test", func(m map[string]any) {
		m["version"] = "1.2.0"
		bothData(m)
	})
	w.mustApply(w.desired(extTestConfig))
	if left := w.state()["ext-test"].Left(); !left.IsZero() {
		t.Errorf("a folder declared again is still left: %+v", left)
	}
	w.edit("ext-test", func(m map[string]any) {
		m["version"] = "1.3.0"
		object(m, "data")["dirs"] = []any{"~/.local/share/ext-test"}
	})
	w.mustApply(w.desired(extTestConfig))

	w.mustApply(ext.Desired{})
	kept, err := ext.KeptOf(w.manifest())
	if err != nil || !slices.Equal(kept["ext-test"].Left().Dirs, []string{"/var/lib/ext-test"}) {
		t.Fatalf("the kept record: %+v %v", kept["ext-test"], err)
	}
	delete(w.pkgs.have, "ext-test-pkg")
	paths, _, _, err := w.e.PurgeTargets("ext-test")
	if err != nil || !slices.Contains(paths, data) {
		t.Fatalf("the purge's targets: %q %v", paths, err)
	}
	if err := w.e.Remove("ext-test", true); err != nil {
		t.Fatal(err)
	}
	if there(t, data) {
		t.Error("the purge left the data folder the update had left")
	}
}

func TestAFailedUpdatesRemovalFindsThePreviousData(t *testing.T) {
	w := newExtWorld(t)
	w.mustApply(w.desired(extTestConfig))
	data := filepath.Join(w.root, "var/lib/ext-test")
	writeTestFile(t, filepath.Join(data, "db"), "rows", 0o600)
	w.edit("ext-test", func(m map[string]any) {
		m["version"] = "1.1.0"
		delete(object(m, "credentials"), "ext_test_db")
		object(m, "data")["dirs"] = []any{"~/.local/share/ext-test"}
	})
	w.pkgs.fail = true
	if err := w.e.Apply(w.desired(extTestConfig)); err == nil {
		t.Fatal("the update's failed hook was not an error")
	}
	w.pkgs.fail = false
	w.mustApply(ext.Desired{})
	if !w.e.B.Store.Has("ext_test_db") || !there(t, filepath.Join(data, "db")) {
		t.Fatal("the removal took the data or the credential kept with them")
	}
	delete(w.pkgs.have, "ext-test-pkg")
	paths, _, creds, err := w.e.PurgeTargets("ext-test")
	if err != nil || !slices.Contains(paths, data) || !slices.Equal(creds, []string{"ext_test_db"}) {
		t.Fatalf("the purge's targets: %q %q %v", paths, creds, err)
	}
	if err := w.e.Remove("ext-test", true); err != nil {
		t.Fatal(err)
	}
	if there(t, data) || w.e.B.Store.Has("ext_test_db") {
		t.Error("the purge left the previous manifest's data or credential")
	}
}

// A dropped package goes only when apt's simulation takes nothing else with it.
func TestADroppedPackageThatWouldTakeAnotherStays(t *testing.T) {
	for _, c := range []struct {
		name    string
		also    []string
		removed bool
	}{
		{"alone", nil, true},
		{"with a dependent", []string{"other-tool"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newExtWorld(t)
			w.mustApply(w.desired(extTestConfig))
			w.aptAlso = c.also
			w.edit("ext-test", func(m map[string]any) {
				m["version"] = "1.1.0"
				delete(m, "packages")
			})
			w.mustApply(w.desired(extTestConfig))
			if !w.run.Called("apt-get -s remove ext-test-pkg") {
				t.Errorf("no simulation: %q", w.run.Calls())
			}
			if got := w.run.Called("apt-get remove -y ext-test-pkg"); got != c.removed {
				t.Errorf("removed %v: %q", got, w.run.Calls())
			}
			said := "kept the packages ext-test-pkg because removing them would also remove other-tool. To remove them all, run sudo apt-get remove ext-test-pkg"
			if got := strings.Contains(w.err.String()+w.out.String(), said); got == c.removed {
				t.Errorf("said %v:\n%s", got, w.text())
			}
		})
	}
	if got := alsoRemoved("Reading package lists...\nRemv ext-test-pkg [1.0]\nRemv libx:amd64 [2]\nRemv ext-test-pkg:amd64 [1.0]\n",
		[]string{"ext-test-pkg"}); !slices.Equal(got, []string{"libx:amd64"}) {
		t.Errorf("alsoRemoved: %q", got)
	}
}
