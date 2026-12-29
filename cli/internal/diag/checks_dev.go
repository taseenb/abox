package diag

import (
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// checkDevAccount: the person's account as the agents' (marker, nologin, its own home 0750 and work, no supplementary
// groups, no ACL on its home); never the service or agents' account, never in docker.
func (d *Doctor) checkDevAccount() {
	m := d.manifestInfo()
	if !m.exists || !m.valid {
		return
	}
	const upgrade = ". Run the installer again with sudo abox upgrade"
	acct := m.in.DevAccount
	if acct.Name == "" {
		d.fail("dev account", "the instance manifest has no person's account"+upgrade)
		return
	}
	entry, exists := sys.LookupPasswd(d.ctx, d.s.Runner, acct.Name)
	if !exists {
		d.fail("dev account", acct.Name+" is recorded but does not exist"+upgrade)
		return
	}
	if !strings.Contains(entry.GECOS, box.DevMarker) {
		d.fail("dev account", acct.Name+" exists without the "+box.DevMarker+" marker")
		return
	}
	home := acct.Home
	if home == "" {
		home = entry.Home
	}
	if !d.test() {
		if groups, _ := sys.SupplementaryGroups(d.ctx, d.s.Runner, acct.Name); slices.Contains(groups, "docker") {
			d.fail("dev account", acct.Name+" is in the docker group, which is root on this box through the root engine's socket. Run sudo gpasswd -d "+
				acct.Name+" docker to remove it")
			return
		}
	}
	agents := m.in.AgentAccount
	drift := ""
	switch {
	case acct.Name == d.p.User || acct.Name == agents.Name:
		drift = "it is the service's or the agents' account"
	case home == d.p.Home || home == agents.Home:
		drift = "its home " + home + " is the service's or the agents' home"
	default:
		drift = d.accountDrift(acct.Name, home, entry)
	}
	if drift != "" {
		d.fail("dev account", acct.Name+" has the marker, but "+drift+upgrade)
		return
	}
	if !d.test() && sys.HasACL(home) {
		d.fail("dev account", home+" has an ACL. Run sudo setfacl -b "+home+" to remove it")
		return
	}
	dev := box.DevAccountRecorded(&m.in, d.p, nil, func(string) (box.Account, bool) { return box.Account{Home: home}, true })
	for _, row := range box.DevManifestRows(dev) {
		if problem := d.rowDrift(row); problem != "" {
			d.fail("dev account", problem)
			return
		}
	}
	d.ok("dev account", acct.Name+" (marker, nologin, no supplementary groups, its own home)")
}
