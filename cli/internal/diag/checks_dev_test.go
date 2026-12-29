package diag

import (
	"os"
	"testing"
)

func TestCheckDevAccount(t *testing.T) {
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkDevAccount).Checks,
		ok("dev account", "abox-dev (marker, nologin, no supplementary groups, its own home)"))
	wantCall(t, w, "getent passwd abox-dev")

	w = newDoctorWorld(t)
	w.write("etc/abox/instance.json", `{"schema":"abox/instance@1","schema_version":1,"account":{"name":"abox","uid":1001,"group":"abox","home":"`+
		w.p.Home+`","marker":"abox-service-account"}}`+"\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkDevAccount).Checks,
		fail("dev account", "the instance manifest has no person's account. Run the installer again with sudo abox upgrade"))

	w = newDoctorWorld(t)
	w.devPasswd = ""
	wantChecks(t, w.checkup((*Doctor).checkDevAccount).Checks,
		fail("dev account", "abox-dev is recorded but does not exist. Run the installer again with sudo abox upgrade"))

	for _, gecos := range []string{"no marker", "abox-agent-account"} {
		w = newDoctorWorld(t)
		w.devPasswd = "abox-dev:x:1003:1003:" + gecos + ":" + w.devHome() + ":/usr/sbin/nologin"
		wantChecks(t, w.checkup((*Doctor).checkDevAccount).Checks,
			fail("dev account", "abox-dev exists without the abox-dev-account marker"))
	}

	upgrade := ". Run the installer again with sudo abox upgrade"
	w = newDoctorWorld(t)
	if err := os.Chmod(w.devHome(), 0o755); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkDevAccount).Checks,
		fail("dev account", "abox-dev has the marker, but its home "+w.devHome()+" has mode 0755, not 0750"+upgrade))

	w = newDoctorWorld(t)
	w.env["ABOX_TEST"] = ""
	w.groups = "abox-dev abox"
	wantChecks(t, w.checkup((*Doctor).checkDevAccount).Checks,
		fail("dev account", "abox-dev has the marker, but it is in the supplementary group abox"+upgrade))

	w = newDoctorWorld(t)
	w.env["ABOX_TEST"] = ""
	w.groups = "abox-dev docker"
	wantChecks(t, w.checkup((*Doctor).checkDevAccount).Checks,
		fail("dev account", "abox-dev is in the docker group, which is root on this box through the root engine's socket. Run sudo gpasswd -d abox-dev docker to remove it"))

	w = newDoctorWorld(t)
	if err := os.Chmod(w.devHome()+"/work", 0o755); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkDevAccount).Checks, fail("dev account", w.devHome()+"/work mode 755, expected 0750"))
}
