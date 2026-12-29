package diag

import (
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// checkHarnessIsolation: with two harnesses or more installed, each one's unit denies every other harness's own paths
// in the agents' home and folders under /run (apply.HiddenFrom), sees no credentials' folder but its own
// (box.CredentialsWall) and runs in its own group (ext.HarnessGroup): a row
// per harness; with one, nothing to say. A unit missing a line fails: config sync renders it again. A missing unit is
// its own row's.
func (d *Doctor) checkHarnessIsolation() {
	ids := apply.HarnessesAt(d.s.FS, d.p)
	if len(ids) < 2 {
		return
	}
	in, _ := box.LoadInstance(d.s.FS, d.p.Instance)
	home := d.ab.Agents().Home
	defer d.aboutHarness(d.about)()
	for _, id := range ids {
		d.about = id
		unit := ext.ActiveHarnessUnit(in, id)
		data, err := d.s.FS.ReadFile(filepath.Join(d.p.Systemd, unit))
		if unit == "" || err != nil {
			continue
		}
		var open []string
		for _, p := range apply.HiddenFrom(d.s.FS, d.p, id, home) {
			if !strings.Contains(string(data), "\nInaccessiblePaths=-"+p+"\n") {
				open = append(open, p)
			}
		}
		if wall := box.CredentialsWall(d.p.Root, "")[0]; !strings.Contains(string(data), "\n"+wall+"\n") {
			open = append(open, d.p.Root+"/run/credentials")
		}
		var says []string
		if len(open) > 0 {
			says = append(says, "can read "+strings.Join(open, ", ")+", another harness's own files")
		}
		if g := ext.HarnessGroup(id); !strings.Contains(string(data), "\nGroup="+g+"\n") {
			says = append(says, "does not run in its own group "+g+", so another harness's processes are readable")
		}
		if len(says) > 0 {
			d.fail(id+" isolation", unit+" "+strings.Join(says, "; ")+". Run sudo abox config sync")
			continue
		}
		d.ok(id+" isolation", unit+" cannot read the other harnesses' own files or processes")
	}
	d.about = ""
	d.checkNoHarnessWall("workspace helper isolation", filepath.Join(d.p.Systemd, box.WorkspaceServiceUnit), box.WorkspaceServiceUnit, home,
		"", "Run sudo abox config sync", "")
	if uid := d.ab.Agents().UID; uid != "" {
		unit := "user@" + uid + ".service"
		d.checkNoHarnessWall("user manager isolation", apply.UserWallDropIn(d.p, uid), unit, home,
			unit+" has no "+apply.UserWallName+" drop-in, so what the agents' user manager starts (systemd-run --user, their user services and containers) can read every harness's own files",
			"Run sudo abox upgrade to write it again", uid)
	}
}

// checkNoHarnessWall: the file at path (unit's own, or its drop-in), of a unit that belongs to no harness, holds every
// line of the wall (apply.HarnessWall), each on a line of its own; for the agents' user manager (manager its uid), the
// line that hides cron's and at's spool too (apply.UserSpoolWall: the manager keeps setgid), and the running manager
// has it, as systemd says (apply.AskUserManager): a lag fails, an answer that cannot say warns. A missing file
// fails with missing when it is said, else it is another row's.
func (d *Doctor) checkNoHarnessWall(name, path, unit, home, missing, fix, manager string) {
	spool := manager != ""
	data, err := d.s.FS.ReadFile(path)
	if err != nil {
		if missing != "" {
			d.fail(name, missing+". "+fix)
		}
		return
	}
	var open []string
	for _, l := range apply.HarnessWall(d.s.FS, d.p, home) {
		if !strings.Contains(string(data), "\n"+l+"\n") {
			_, p, _ := strings.Cut(l, "=")
			open = append(open, strings.TrimSuffix(strings.TrimPrefix(p, "-"), ":ro"))
		}
	}
	if len(open) > 0 {
		d.fail(name, unit+" can read "+strings.Join(open, ", ")+", a harness's own files. "+fix)
		return
	}
	if spool && !strings.Contains(string(data), "\n"+apply.UserSpoolWall(d.p.Root)+"\n") {
		d.fail(name, unit+" can queue a cron or at job, which runs outside the wall and can read every harness's own files. "+fix)
		return
	}
	if spool {
		m := apply.AskUserManager(d.ctx, d.s.Runner, d.s.FS, d.p, manager)
		if m.Lag != "" {
			d.fail(name, unit+" runs without its drop-in's wall ("+m.Lag+"), so what it starts (systemd-run --user, the agents' user services and containers) can read every harness's own files. Run sudo abox upgrade to restart it")
			return
		}
		if m.Unknown != "" {
			d.warn(name, "could not tell whether "+unit+" runs with its drop-in's wall ("+m.Unknown+"). Run sudo systemctl restart "+unit+" to be sure it does")
			return
		}
		d.ok(name, unit+" cannot read any harness's own files or queue a cron or at job")
		return
	}
	d.ok(name, unit+" cannot read any harness's own files")
}
