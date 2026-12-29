package apply

import (
	"errors"
	"fmt"
	"io/fs"
	"strconv"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// ConvergeFirewall installs and enables the firewall's unit and loads its table again: another tool's flush leaves the
// unit active with no table, so a start would do nothing.
func (b *Units) ConvergeFirewall() error {
	for _, step := range []func() error{
		func() error { return b.installUnits(box.FirewallUnit) },
		b.ReloadSystemd,
		func() error { return b.Enable(box.FirewallUnit, false) },
		func() error { return sys.Systemctl(b.ctx(), b.S.Runner, "reload-or-restart", box.FirewallUnit) },
	} {
		if err := step(); err != nil {
			return fmt.Errorf("the firewall that keeps the extensions, the agents and the sessions off the local network did not load: %w. "+
				"Run sudo journalctl -u %s to see why, then sudo abox config sync", err, box.FirewallUnit)
		}
	}
	return nil
}

// HeldIDs: the ids that the firewall keeps off the local network, as the unit gives them to nft: the agents' account, the
// person's and the service account, each with its subordinate ids, which its programs can take in a user namespace. An
// account that is missing is an error: a table without it would be silently open.
func (b *Units) HeldIDs() (string, error) {
	subids, err := b.S.FS.ReadFile(b.P.Root + "/etc/subuid")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("cannot read the subordinate ids that the firewall holds: %w", err)
	}
	service := b.P.UID
	if service == "" {
		service = b.serviceUID()
	}
	agents, dev := b.Agents(), b.devNow()
	var ids []box.IDRange
	for _, a := range [][2]string{{b.P.User, service}, {agents.User, agents.UID}, {dev.User, dev.UID}} {
		user, uid := a[0], a[1]
		id, err := strconv.Atoi(uid)
		if err != nil || id <= 0 {
			if testhooks.Test(b.S.Getenv) {
				continue
			}
			return "", fmt.Errorf("the account %s has no uid, so the firewall cannot hold it. Run the installer again", user)
		}
		own, _ := box.SubordinateIDs(string(subids), user, uid)
		ids = append(append(ids, box.IDRange{First: id, Last: id}), own...)
	}
	return box.IDSet(ids), nil
}
