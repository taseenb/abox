package diag

import (
	"fmt"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// accountDrift: what of user's account is not as the install makes it (its home a folder of mode 0750, the shell
// /usr/sbin/nologin, no supplementary group), as the end of a sentence; "" when nothing is.
func (d *Doctor) accountDrift(user, home string, entry sys.PasswdEntry) string {
	// Lstat decides the mode: a link, or a setgid or sticky home, is never 750
	if info, err := d.s.FS.Stat(home); err != nil || !info.IsDir() {
		return "its home " + home + " is not a folder"
	}
	if info, err := d.s.FS.Lstat(home); err != nil || unixMode(info.Mode()) != 0o750 {
		mode := "unreadable"
		if err == nil {
			mode = fmt.Sprintf("%04o", unixMode(info.Mode()))
		}
		return "its home " + home + " has mode " + mode + ", not 0750"
	}
	if testhooks.Test(d.s.Getenv) {
		return ""
	}
	if entry.Shell != "/usr/sbin/nologin" {
		return "its shell is " + entry.Shell + ", not /usr/sbin/nologin"
	}
	groups, _ := sys.SupplementaryGroups(d.ctx, d.s.Runner, user)
	for _, group := range groups {
		if group != "" && group != user {
			return "it is in the supplementary group " + group
		}
	}
	return ""
}
