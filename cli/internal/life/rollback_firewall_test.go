package life

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// firewall: the unit as the box holds it, enabled and in the manifest.
func (b *upgradeBox) firewall() (unit, link string) {
	b.t.Helper()
	unit = filepath.Join(b.p.Systemd, box.FirewallUnit)
	link = filepath.Join(b.p.Systemd, "sysinit.target.wants", box.FirewallUnit)
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(unit, []byte("[Unit]\n"), 0o644); err != nil {
		b.t.Fatal(err)
	}
	if err := os.Symlink(unit, link); err != nil {
		b.t.Fatal(err)
	}
	return unit, link
}

// A failed upgrade that brought the firewall takes it out with the rollback: its stop deletes the table.
func TestTheRollbackLeavesNoFirewallTheSnapshotHasNot(t *testing.T) {
	b := newUpgradeBox(t)
	b.units("abox-opencode.service")
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	unit, link := b.firewall()
	b.run = &systest.FakeRunner{}
	b.u.S.Runner = b.run
	b.units("abox-opencode.service")
	if !b.u.Rollback(dir) {
		t.Fatalf("the rollback did not verify:\n%s", b.err.String())
	}
	if calls := b.run.Calls(); !slices.Contains(calls, "systemctl disable --now "+box.FirewallUnit) {
		t.Errorf("the firewall was not stopped and disabled:\n%s", strings.Join(calls, "\n"))
	}
	for _, path := range []string{unit, link} {
		if _, err := os.Lstat(path); err == nil {
			t.Errorf("%s is left", path)
		}
	}
}

// The agents' own processes outlive the units' stop, so the firewall is never down: it loads again, in place, before
// anything starts.
func TestTheRollbackKeepsTheFirewallUp(t *testing.T) {
	b := newUpgradeBox(t)
	b.firewall()
	b.units("abox-opencode.service", box.FirewallUnit)
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	b.run = &systest.FakeRunner{}
	b.u.S.Runner = b.run
	b.units("abox-opencode.service", box.FirewallUnit)
	if !b.u.Rollback(dir) {
		t.Fatalf("the rollback did not verify:\n%s", b.err.String())
	}
	calls := b.run.Calls()
	load := slices.Index(calls, "systemctl reload-or-restart "+box.FirewallUnit)
	start := slices.IndexFunc(calls, func(c string) bool { return strings.HasPrefix(c, "systemctl start ") })
	if slices.Contains(calls, "systemctl stop "+box.FirewallUnit) || load < 0 || start < load {
		t.Errorf("loaded at %d, first start at %d:\n%s", load, start, strings.Join(calls, "\n"))
	}
}

func TestTheUninstallTakesTheFirewallDownLast(t *testing.T) {
	u, _, run := runWorld(t, "", func(run *systest.FakeRunner, p box.Paths) {
		run.On("getent", "passwd", "abox-agent").Prints("abox-agent:x:1002:1002:abox-agent-account:" + p.Root + "/home/abox-agent:/usr/sbin/nologin\n")
		run.On("id", "-u", "abox-agent").Prints("1002\n")
	})
	u.manifest = box.Instance{Units: []string{box.FirewallUnit, "abox-agentd.service"}}
	u.agents, u.agentsName = &AgentsAccount{Ctx: u.Ctx, S: u.S, P: u.P, Box: u.Box}, "abox-agent"
	if err := u.units(); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range run.Calls() {
		if c, ok := strings.CutPrefix(c, "systemctl "); ok {
			got = append(got, c)
		}
	}
	if want := []string{"disable --now abox-agentd.service", "stop user@1002.service", "disable --now " + box.FirewallUnit, "reset-failed abox-*"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}
