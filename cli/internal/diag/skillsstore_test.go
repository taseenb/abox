package diag

import (
	"os"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// The skills bind is optional, so the doctor says a missing store.
func TestTheDoctorSaysAMissingSkillsStore(t *testing.T) {
	w := newDoctorWorld(t)
	w.write("etc/abox/config.json", `{"schema_version":1,"extensions":{"opencode":{}}}`, 0o644)
	w.write("etc/systemd/system/abox-opencode.service", "[Service]\n", 0o644)
	store := box.SkillsStore(w.p)
	if err := os.RemoveAll(store); err != nil {
		t.Fatal(err)
	}
	got := only(w.checkup((*Doctor).checkSkillsStore).Checks, "skills store")
	wantChecks(t, got, fail("skills store", store+" is missing, so the agents run without the box's skills. Run sudo abox config sync"))
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	again := only(w.checkup((*Doctor).checkSkillsStore).Checks, "skills store")
	wantChecks(t, again[len(again)-1:], ok("skills store", store))
}
