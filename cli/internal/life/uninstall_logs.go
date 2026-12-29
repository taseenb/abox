package life

import "github.com/taseenb/abox/cli/internal/box"

// logs: a logs folder goes with --purge-logs; else it is kept and named in the retained record.
func (u *Uninstall) logs(path string) error {
	if u.Opt.PurgeLogs {
		return u.remove(path)
	}
	if u.existsFollowing(path) {
		u.retained = append(u.retained, path)
	}
	u.info("kept logs at %s (use --purge-logs to remove)", path)
	return nil
}

// gatewayLogs: the gateway's audit folder (systemd's LogsDirectory=, recorded nowhere) is a logs folder too, when the
// box has one.
func (u *Uninstall) gatewayLogs() error {
	if gw := box.GatewayLogDir(u.P); u.existsFollowing(gw) {
		return u.logs(gw)
	}
	return nil
}
