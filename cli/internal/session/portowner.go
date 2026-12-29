package session

import (
	"fmt"
	"net/netip"
	"strconv"

	"github.com/taseenb/abox/cli/internal/box"
)

// heldByPerson: true when every listener on the server's port is the person's account's; false when none listens yet;
// an error, which ends the wait, when another account holds the port or its owner cannot be told.
func heldByPerson(d Deps, dev box.DevAccount) (bool, error) {
	addr := box.DevHarnessAddr()
	uid, err := strconv.ParseUint(dev.UID, 10, 32)
	if err != nil || d.Owners == nil {
		return false, fmt.Errorf("the account %s has no known user id, so abox cannot tell who listens on %s. The session does not open", dev.User, addr)
	}
	owners, err := d.Owners(netip.MustParseAddrPort(addr))
	if err != nil {
		return false, fmt.Errorf("could not tell who listens on %s: %v. The session does not open", addr, err)
	}
	for _, o := range owners {
		if o != uint32(uid) {
			return false, fmt.Errorf("another account (uid %d) holds %s, the port of %s's server. The session does not open, so its password stays on the box. Run sudo ss -ltnp 'sport = :%d' to see which process holds it",
				o, addr, dev.User, box.DevHarnessPort)
		}
	}
	return len(owners) > 0, nil
}
