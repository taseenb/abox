package diag

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// An outside extension whose last apply failed fails its line (the record's state, not only its tree).
func TestTheDoctorSaysAnOutsideExtensionsLastApplyFailed(t *testing.T) {
	const name = "outside extension " + helloID
	w := newDoctorWorld(t)
	w.writeManifest()
	digest := w.addHello(true)
	w.writeManifest(`,"extensions":{"` + helloID + `":{"v":3,"origin":"outside","version":"1.0.0","options_hash":"",` +
		`"status":"failed","digest":"` + digest + `","journal":[{"n":1,"kind":"unit","key":"abox-outside-hello.service","undo":"remove","gen":1}]}}`)
	wantChecks(t, outsideChecks(w), Check{StatusFail, name,
		"its last apply failed before it ended. Run sudo abox config sync to apply it again", ""})
}

// An outside extension the catalog leaves out warns on the config line and fails on its own: one cause, one failure.
func TestALeftOutOutsideExtensionFailsOnlyItsOwnLine(t *testing.T) {
	w := newDoctorWorld(t)
	w.writeManifest()
	w.addHello(true)
	config := strings.Replace(doctorConfig, `"extensions": {"docker": {}`, `"extensions": {"docker": {}, "`+helloID+`": {}`, 1)
	w.write("etc/abox/config.json", config, 0o644)
	w.write("home/tester/.abox/config.json", config, 0o600)
	wantChecks(t, w.checkup((*Doctor).checkConfig).Checks,
		ok("admin config", w.adminConfig),
		ok("deployed config", w.p.ConfigDeployed))

	w.write(strings.TrimPrefix(filepath.Join(box.OutsideCatalog(w.p), helloID, ext.OutsideTree, "hooks", "up"), w.root+"/"), "#!/bin/sh\necho changed\n", 0o755)
	said := func(file string) string {
		return file + " names outside extension " + helloID + ", which the catalog leaves out. See its own line"
	}
	w.newDoctor()
	wantChecks(t, w.checkup((*Doctor).checkConfig).Checks,
		warn("admin config", said(w.adminConfig)),
		warn("deployed config", said(w.p.ConfigDeployed)))
	if got := outsideChecks(w); len(got) != 1 || got[0].Status != StatusFail {
		t.Errorf("the extension's own line: %s", showChecks(got))
	}

	w.write("home/tester/.abox/config.json", strings.Replace(config, `"docker": {}`, `"docker": {}, "nope": {}`, 1), 0o600)
	w.newDoctor()
	wantChecks(t, w.checkup((*Doctor).checkConfig).Checks,
		fail("admin config", w.adminConfig+" fails schema 4 validation: extensions.nope: no such extension. The catalog has claude-code, docker, github, hindsight, mise, opencode (and 1 more)"),
		warn("deployed config", said(w.p.ConfigDeployed)),
		warn("config drift", "the admin source differs from the deployed configuration. Run sudo abox config sync"))
}
