package diag

import (
	"net/netip"
	"path/filepath"
	"strconv"

	"github.com/taseenb/abox/cli/internal/sys"
)

// socketProblem answers what is wrong with the socket unit that holds the port of name (the gateway, the secrets proxy)
// as root, or "". again: the fix, as the end of the sentence.
func (d *Doctor) socketProblem(unit, name, again string) string {
	if !isRegular(d.s.FS, filepath.Join(d.p.Systemd, unit)) {
		return unit + " is missing, so nothing holds the " + name + "'s port while the " + name + " is down" + again
	}
	if sys.Systemctl(d.ctx, d.s.Runner, "is-enabled", "--quiet", unit) != nil || sys.Systemctl(d.ctx, d.s.Runner, "is-active", "--quiet", unit) != nil {
		return unit + " is not enabled and active" + again
	}
	return ""
}

// portOwner answers "" when every listener a connection to addr reaches is root's (systemd's socket unit), else which
// account holds the port.
func (d *Doctor) portOwner(unit, addr string) string {
	uids, err := sys.ListenOwners(sys.RootedProc{FS: d.s.FS, Root: d.p.Root}, netip.MustParseAddrPort(addr))
	if err != nil {
		return "abox cannot tell who holds " + addr + " (" + err.Error() + "). Run sudo abox doctor again"
	}
	for _, uid := range uids {
		if uid != 0 {
			return addr + " is held by uid " + strconv.FormatUint(uint64(uid), 10) + ", not by root's " + unit +
				". Stop that process, then run sudo systemctl restart " + unit
		}
	}
	return ""
}
