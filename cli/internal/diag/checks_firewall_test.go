package diag

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

func shippedFirewall(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(box.FirewallFile("../../.."))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), box.FirewallRuleMark); n != 11 {
		t.Fatalf("the shipped table has %d marked rules, not 11", n)
	}
	return string(data)
}

// loadedFirewall: the shipped table as nft lists it with the ids loaded.
func loadedFirewall(t *testing.T, ids string) string {
	return strings.Replace(shippedFirewall(t), "$held", ids, -1)
}

// the test world's accounts: abox 1001, abox-agent 1002, abox-dev 1003
const heldIDs = "{ 1001-1003 }"

const firewallFix = ". It keeps the extensions, the agents and the sessions off the local network. Run sudo abox doctor --fix"

func TestTheDoctorCountsTheFirewallsRules(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(w *phase2World)
		want  Check
	}{
		{"loaded", func(*phase2World) {}, ok("firewall", "the extensions, the agents and the sessions stay off the local network")},
		{"flushed by another tool", func(w *phase2World) { w.firewall, w.firewallExit = "", 1 },
			fail("firewall", "the table inet abox holds 0 of its 11 rules"+firewallFix)},
		{"a rule removed", func(w *phase2World) { w.firewall = strings.Replace(w.firewall, box.FirewallRuleMark, `comment "`, 1) },
			fail("firewall", "the table inet abox holds 10 of its 11 rules"+firewallFix)},
		{"the unit stopped", func(w *phase2World) { w.inactive[box.FirewallUnit] = true },
			fail("firewall", box.FirewallUnit+" is not active"+firewallFix)},
		{"the unit disabled", func(w *phase2World) { w.enabled[box.FirewallUnit] = "disabled" },
			fail("firewall", box.FirewallUnit+" is not enabled"+firewallFix)},
		{"loaded, without braces and over two lines", func(w *phase2World) {
			w.write("etc/subuid", "abox-agent:100000:65536\n", 0o644)
			w.write("etc/systemd/system/"+box.FirewallUnit, `ExecStart=nft -D "held={ 1001-1003, 100000-165535 }"`, 0o644)
			w.firewall = loadedFirewall(t, "{ 1001-1003,\n\t\t\t     100000-165535 }")
		}, ok("firewall", "the extensions, the agents and the sessions stay off the local network")},
		{"ids given to the agents later", func(w *phase2World) { w.write("etc/subuid", "abox-agent:100000:65536\n", 0o644) },
			fail("firewall", box.FirewallUnit+" does not hold the ids that the accounts have now (/etc/passwd, /etc/subuid)"+firewallFix)},
		{"a table loaded with other ids", func(w *phase2World) { w.firewall = loadedFirewall(t, "{ 1001-1002 }") },
			fail("firewall", "the table inet abox does not hold the ids that the accounts have now (/etc/passwd, /etc/subuid)"+firewallFix)},
		{"systemd-nsresourced gives ids", func(w *phase2World) {
			w.write("run/systemd/io.systemd.NamespaceResource", "", 0o666)
			w.write("sys/kernel/security/lsm", "lockdown,capability,apparmor,bpf\n", 0o444)
		}, warn("firewall", "systemd-nsresourced gives any program ids that the firewall does not hold, so a program of the agents can reach the "+
			"local network. If nothing on this machine needs it, run sudo systemctl mask --now systemd-nsresourced.socket systemd-nsresourced.service")},
		{"systemd-nsresourced masked, its socket's file left", func(w *phase2World) {
			w.write("run/systemd/io.systemd.NamespaceResource", "", 0o666)
			w.write("sys/kernel/security/lsm", "lockdown,capability,apparmor,bpf\n", 0o444)
			w.inactive["systemd-nsresourced.socket"], w.inactive["systemd-nsresourced.service"] = true, true
		}, ok("firewall", "the extensions, the agents and the sessions stay off the local network")},
		{"systemd-nsresourced without its kernel module", func(w *phase2World) {
			w.write("run/systemd/io.systemd.NamespaceResource", "", 0o666)
			w.write("sys/kernel/security/lsm", "lockdown,capability,apparmor\n", 0o444)
		}, ok("firewall", "the extensions, the agents and the sessions stay off the local network")},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newPhase2World(t)
			c.setup(w)
			wantChecks(t, w.checkup((*Doctor).checkFirewall).Checks, c.want)
		})
	}
}

// doctor --fix loads a flushed table again, and touches a loaded one not at all.
func TestTheRepairLoadsAFlushedFirewall(t *testing.T) {
	load := "systemctl reload-or-restart " + box.FirewallUnit
	w := fixWorld(t)
	lines := &repairLines{}
	r := w.repair()
	r.Steps = lines
	if err := w.d.Fix(r); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(w.run.Calls(), load) {
		t.Error("a loaded table was loaded again")
	}
	w.firewall, w.firewallExit = "", 1
	if err := w.d.Fix(r); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(w.run.Calls(), load) || !slices.Contains(lines.said, "✓ Fixed: the firewall") {
		t.Errorf("the flushed table was not loaded again: %v\n%s", lines.said, strings.Join(w.run.Calls(), "\n"))
	}
}
