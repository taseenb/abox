package life

import "github.com/taseenb/abox/cli/internal/sys"

// checkFirewallSupport: the kernel has nf_tables, loaded already or as a module (modprobe loads nothing here).
func (p *Preflight) checkFirewallSupport() {
	if !p.isDir(p.P.Root + "/sys/module/nf_tables") {
		res, err := p.S.Runner.Run(p.Ctx, sys.Cmd{Name: "modprobe", Args: []string{"--dry-run", "--quiet", "nf_tables"}, Timeout: sys.TimeoutQuick})
		if err != nil || !res.OK() {
			p.line("fail", "firewall", "the kernel has no nf_tables, which abox needs to keep the extensions off the local network. Use a kernel that has it")
			return
		}
	}
	p.line("ok", "firewall", "the kernel has nf_tables")
}
