package diag

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// checkFirewall: abox's own table is loaded and stays so after a reboot.
func (d *Doctor) checkFirewall() {
	if fault := d.firewallFault(); fault != "" {
		d.fail("firewall", fault+". It keeps the extensions, the agents and the sessions off the local network. Run sudo abox doctor --fix")
		return
	}
	if d.idsHandedOut() {
		d.warn("firewall", "systemd-nsresourced gives any program ids that the firewall does not hold, so a program of the agents can reach the "+
			"local network. If nothing on this machine needs it, run sudo systemctl mask --now systemd-nsresourced.socket systemd-nsresourced.service")
		return
	}
	d.ok("firewall", "the extensions, the agents and the sessions stay off the local network")
}

// idsHandedOut: systemd-nsresourced (systemd-container's) listens, and the kernel has the module without which it gives no
// ids. Its ids come from a range that the admin's own containers use too, so the table does not hold them.
func (d *Doctor) idsHandedOut() bool {
	if _, err := d.s.FS.Stat(filepath.Join(d.p.Root, "/run/systemd/io.systemd.NamespaceResource")); err != nil {
		return false
	}
	// a stopped socket leaves its file
	if !slices.ContainsFunc(sys.UnitStates(d.ctx, d.s.Runner, "systemd-nsresourced.socket", "systemd-nsresourced.service"), sys.UnitState.IsActive) {
		return false
	}
	modules, _ := d.s.FS.ReadFile(filepath.Join(d.p.Root, "/sys/kernel/security/lsm"))
	return slices.Contains(strings.Split(strings.TrimSpace(string(modules)), ","), "bpf")
}

// firewallFault: what is wrong with the firewall, "" for nothing. The unit stays active when another tool flushes the
// table, so the loaded rules are counted, by their comments, against the shipped file's. The ids that the table holds are
// compared with the accounts' now, in the unit (the next load) and in the table. Another edit in place is not seen.
func (d *Doctor) firewallFault() string {
	st := sys.UnitStates(d.ctx, d.s.Runner, box.FirewallUnit)[0]
	switch {
	case !st.IsActive():
		return box.FirewallUnit + " is not active"
	case st.Enabled != "enabled":
		return box.FirewallUnit + " is not enabled"
	}
	shipped, _ := d.s.FS.ReadFile(box.FirewallFile(d.p.Tree))
	want := strings.Count(string(shipped), box.FirewallRuleMark)
	if want == 0 {
		return box.FirewallFile(d.p.Tree) + " is missing or has no rules"
	}
	ids, err := d.ab.HeldIDs()
	if err != nil {
		return err.Error()
	}
	const stale = " does not hold the ids that the accounts have now (/etc/passwd, /etc/subuid)"
	if unit, _ := d.s.FS.ReadFile(filepath.Join(d.p.Systemd, box.FirewallUnit)); !strings.Contains(string(unit), box.FirewallHeld(ids)) {
		return box.FirewallUnit + stale
	}
	res, _ := d.s.Runner.Run(d.ctx, sys.Cmd{Name: "nft", Args: slices.Concat([]string{"list", "table"}, box.FirewallTable), Timeout: sys.TimeoutQuick})
	if have := strings.Count(string(res.Stdout), box.FirewallRuleMark); have != want {
		return fmt.Sprintf("the table %s holds %d of its %d rules", strings.Join(box.FirewallTable, " "), have, want)
	}
	// nft breaks a long set's line, and lists a set of one without its braces
	bare := func(s string) string {
		return strings.Join(strings.Fields(strings.NewReplacer("{", " ", "}", " ").Replace(s)), " ")
	}
	if !strings.Contains(bare(string(res.Stdout)), bare("meta skuid "+ids+" goto held")) {
		return "the table " + strings.Join(box.FirewallTable, " ") + stale
	}
	return ""
}
