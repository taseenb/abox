package apply

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// The table closes what the extensions' sandbox closes: the same ranges, and the same stubs answer names only.
func TestTheFirewallsRangesAreTheSandboxs(t *testing.T) {
	data, err := os.ReadFile(box.FirewallFile(repo(t)))
	if err != nil {
		t.Fatal(err)
	}
	var sets [][]string
	for _, m := range regexp.MustCompile(`(?:ip daddr|define local[46] =) \{ ([^}]*) \}`).FindAllStringSubmatch(string(data), -1) {
		sets = append(sets, strings.Split(m[1], ", "))
	}
	if len(sets) != 3 {
		t.Fatalf("%d address sets, not IPv4, IPv6 and the stubs: %v", len(sets), sets)
	}
	if !slices.Equal(sets[2], ext.SandboxStubs) {
		t.Errorf("the stubs are %v, the sandbox's %v", sets[2], ext.SandboxStubs)
	}
	var want []string
	for _, p := range slices.Concat(box.OwnRanges, box.LANRanges) {
		want = append(want, strings.TrimSuffix(strings.TrimSuffix(p, "/32"), "/128")) // nft writes one address bare
	}
	got := slices.Concat(sets[0], sets[1])
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the table closes\n %v\nthe sandbox\n %v", got, want)
	}
}

// firewallWorld: an apply of a changed configuration, ready to run; converged says whether the extensions converged and
// the calls made before them.
func firewallWorld(t *testing.T, rules func(*systest.FakeRunner)) (w *world, f *systest.FakeRunner, source string, converged func() (bool, []string)) {
	t.Helper()
	w, f = agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	rules(f)
	for _, tool := range []string{"systemctl", "rsync", "chmod", "bash", filepath.Join(w.b.P.Tree, "runner", "node_modules", ".bin", "tsx")} {
		f.On(tool)
	}
	w.env["PATH"] = os.Getenv("PATH")
	source = filepath.Join(w.root, "admin.json")
	data, _ := os.ReadFile(w.b.P.ConfigDeployed)
	writeFile(t, source, strings.Replace(string(data), `"default": "deepseek/deepseek-flash"`, `"default": "deepseek/deepseek-pro"`, 1))
	ran, before := false, []string(nil)
	w.b.Extensions = func(*box.Config) error {
		ran, before = true, f.Calls()
		return nil
	}
	return w, f, source, func() (bool, []string) { return ran, before }
}

func TestAnApplyLoadsTheFirewallBeforeTheExtensions(t *testing.T) {
	w, _, source, converged := firewallWorld(t, func(*systest.FakeRunner) {})
	if err := w.b.Apply(source, false); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	ran, before := converged()
	if !ran {
		t.Fatal("the extensions did not converge")
	}
	last := -1
	for _, call := range []string{"systemctl daemon-reload", "systemctl enable " + box.FirewallUnit, "systemctl reload-or-restart " + box.FirewallUnit} {
		i := slices.Index(before, call)
		if i <= last {
			t.Fatalf("%q is missing or out of order before the extensions:\n%s", call, strings.Join(before, "\n"))
		}
		last = i
	}
	unit, err := os.ReadFile(filepath.Join(w.b.P.Systemd, box.FirewallUnit))
	if strings.Contains(string(unit), "\nCondition") {
		t.Error("a condition of the unit skips the load and says nothing")
	}
	if err != nil || !strings.Contains(string(unit), "ExecStart=/usr/sbin/nft -D \"held={ "+testServiceUID+"-"+testAgentUID+" }\" -f "+box.FirewallFile(w.b.P.Tree)+"\n") {
		t.Errorf("the installed unit (%v):\n%s", err, unit)
	}
	if in, err := w.b.Instance.Read(); err != nil || !slices.Contains(in.Units, box.FirewallUnit) {
		t.Errorf("the manifest does not record %s (%v), so an uninstall would leave it", box.FirewallUnit, err)
	}
}

func TestAFirewallThatDoesNotLoadStopsTheApply(t *testing.T) {
	w, _, source, converged := firewallWorld(t, func(f *systest.FakeRunner) {
		f.On("systemctl", "reload-or-restart", box.FirewallUnit).Exits(1).Complains("Job for abox-firewall.service failed.\n")
	})
	deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
	err := w.b.Apply(source, false)
	if err == nil {
		t.Fatal("the apply went on without the firewall")
	}
	for _, want := range []string{"did not load", "Job for abox-firewall.service failed.", "sudo journalctl -u " + box.FirewallUnit, "sudo abox config sync"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %q: %v", want, err)
		}
	}
	if ran, _ := converged(); ran {
		t.Error("the extensions converged without the firewall")
	}
	if now, _ := os.ReadFile(w.b.P.ConfigDeployed); string(now) != string(deployed) {
		t.Error("the configuration was deployed")
	}
}

// The unit names the three accounts by id, with every subordinate range of each, whichever way /etc/subuid names it.
func TestTheFirewallHoldsTheAccountsAndTheirSubordinateIDs(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"))
	delete(w.env, "ABOX_TEST")
	delete(w.env, "ABOX_AGENT_UID_NUM")
	w.b.P.UID = ""
	uids := map[string]string{w.b.P.User: "997", "abox-agent": "996", "abox-dev": "1002"}
	w.b.LookupAccount = func(name string) (box.Account, bool) {
		uid, ok := uids[name]
		return box.Account{UID: uid, Group: name, Home: "/home/" + name}, ok
	}
	unit := func() (string, error) {
		w.b.forgetAgents()
		text, err := w.b.RenderUnit(filepath.Join(repo(t), "systemd", box.FirewallUnit))
		return string(text), err
	}
	for _, c := range []struct{ name, subuid, want string }{
		{"no file", "", "{ 996-997, 1002 }"},
		{"another account's", "admin:100000:65536\n", "{ 996-997, 1002 }"},
		{"several, by name and by id", "admin:100000:65536\nabox-dev:165536:65536\n1002:500000:10\nabox-agent:300000:1000\nabox-agent:231072:65536\nbroken\nabox-dev:9:x\n",
			"{ 996-997, 1002, 165536-296607, 300000-300999, 500000-500009 }"},
	} {
		if c.subuid != "" {
			writeFile(t, filepath.Join(w.root, "etc", "subuid"), c.subuid)
		}
		text, err := unit()
		if err != nil || strings.Count(text, `/usr/sbin/nft -D "held=`+c.want+`" -f `) != 2 {
			t.Errorf("%s (%v): the unit's start and reload do not both hold %s:\n%s", c.name, err, c.want, text)
		}
	}
	for name := range uids {
		uid := uids[name]
		delete(uids, name)
		if _, err := unit(); err == nil || !strings.Contains(err.Error(), "the account "+name+" has no uid") {
			t.Errorf("without %s the table would be silently open: %v", name, err)
		}
		uids[name] = uid
	}
}

// Without the ids the rules' file does not load, so a table that holds no account cannot be.
func TestTheFirewallsFileNeedsTheIDs(t *testing.T) {
	data, err := os.ReadFile(box.FirewallFile(repo(t)))
	if err != nil {
		t.Fatal(err)
	}
	if text := string(data); !strings.Contains(text, "meta skuid $held goto held comment") || strings.Contains(text, "define held") {
		t.Error("the file gives held a value of its own, or does not use it")
	}
}
