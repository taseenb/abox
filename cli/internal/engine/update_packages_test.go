package engine

import (
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// Dropping a package another extension also recorded keeps it on the box, and the plan says so.
func TestAnUpdateKeepsAPackageAnotherExtensionUses(t *testing.T) {
	w := newExtWorld(t)
	both := w.desired(`{"extensions": {"ext-test": {}, "ext-dep": {}}}`)
	w.mustApply(both)
	if err := w.e.update("ext-dep", func(inst *ext.Installed) {
		w.e.put("ext-dep", inst, entryWith(ext.KindPackage, "ext-test-pkg", ext.EntryData{Provenance: "created"}))
	}); err != nil {
		t.Fatal(err)
	}
	w.pkgs.have["ext-test-pkg"] = true
	w.edit("ext-test", func(m map[string]any) {
		m["version"] = "1.1.0"
		delete(m, "packages")
	})
	changes, err := w.e.Plan(both)
	if err != nil || len(changes) != 1 || changes[0].ID != "ext-test" || changes[0].Action != ext.ActionUpdate {
		t.Fatalf("plan %+v %v", changes, err)
	}
	if lines := strings.Join(changes[0].Lines, "\n"); strings.Contains(lines, "ext-test-pkg") {
		t.Errorf("the plan removes the package ext-dep uses:\n%s", lines)
	}
	w.mustApply(both)
	if w.run.Called("apt-get remove -y ext-test-pkg") {
		t.Errorf("the update removed the package ext-dep uses: %q", w.run.Calls())
	}
	if inst := w.state()["ext-test"]; inst.Version != "1.1.0" || slices.ContainsFunc(inst.All().Packages, func(p ext.Package) bool { return p.Name == "ext-test-pkg" }) {
		t.Errorf("ext-test's record: %+v", inst)
	}
}
