package apply

import (
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// UseSystemdVersion gives the Box the systemd version its caller already asked (the installer's preflight).
func (b *Box) UseSystemdVersion(v int) { b.systemd = &v }

// SandboxHost is what this box adds to an outside extension's sandbox: PrivatePIDs= where systemd has it, the service,
// agents and admin homes hidden by name, and its name servers that the address lists would close. A systemd version it cannot read is
// the error (only a read is kept).
func (b *Box) SandboxHost(in *box.Instance) (ext.SandboxHost, error) {
	if b.systemd == nil {
		v, err := sys.SystemdVersion(b.ctx(), b.S.Runner)
		if err != nil {
			return ext.SandboxHost{}, err
		}
		b.systemd = &v
	}
	return SandboxHostOf(b.P, *b.systemd, b.Agents().Home, in, ResolvConf(b.S.FS, b.P)), nil
}

// SandboxHostOf: in is the instance manifest (nil: none), whose admin's home is hidden too; resolvConf is the
// box's (ResolvConf). Every render and the doctor's compare take their host from here.
func SandboxHostOf(p box.Paths, systemd int, agentsHome string, in *box.Instance, resolvConf string) ext.SandboxHost {
	h := ext.SandboxHost{PrivatePIDs: systemd >= ext.PrivatePIDsSince, Resolvers: ext.OpenResolvers(resolvConf)}
	admin := ""
	if in != nil {
		admin = in.Admin.Home
	}
	for _, home := range []string{p.Home, agentsHome, admin} {
		if home = filepath.Clean(home); filepath.IsAbs(home) && home != "/" {
			h.Homes = ext.Add(h.Homes, home)
		}
	}
	return h
}

// ResolvConf: the box's /etc/resolv.conf; "" when it cannot be read (no name server is then opened).
func ResolvConf(fsys sys.FS, p box.Paths) string {
	conf, _ := fsys.ReadFile(p.Root + "/etc/resolv.conf")
	return string(conf)
}
