package ext

import (
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
)

func sandboxGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "golden", "sandbox", name)
	if clitest.Updating() {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := clitest.ReadGolden(t, path)
	if err != nil {
		t.Fatalf("%v (run the test with -update to create it)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs from its golden file (run with -update to accept)\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func boxPaths(t *testing.T, root string) box.Paths {
	t.Helper()
	p, err := box.PathsFromEnv(func(k string) string {
		if k == "ABOX_ROOT" {
			return root
		}
		return ""
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func helloSandbox(t *testing.T, root string) (*Manifest, Sandbox) {
	t.Helper()
	m, problems := loadOutside(t, outsideHello())
	if problems != nil {
		t.Fatal(strings.Join(problems, "\n"))
	}
	p := boxPaths(t, root)
	return m, Sandbox{P: p, Tree: box.OutsideCatalog(p) + "/hello/" + OutsideTree,
		DataDirs: []string{root + "/var/lib/hello", root + "/var/backups/hello/db"},
		Host:     SandboxHost{PrivatePIDs: true, Homes: []string{root + "/srv/abox", root + "/srv/abox-agent", root + "/home/admin"}}}
}

func TestTheHookSandboxIsPinned(t *testing.T) {
	m, s := helloSandbox(t, "")
	sandboxGolden(t, "hook-offline.txt", strings.Join(SandboxProfile(m, s), "\n")+"\n")
	s.Dump = "/var/backups/abox/hello/final-20261119T000000Z"
	sandboxGolden(t, "hook-dump.txt", strings.Join(SandboxProfile(m, s), "\n")+"\n")
}

func serviceLines(m *Manifest, s Sandbox, network bool) []string {
	return s.lines(m, "abox-hello.service", network, false, false)
}

// /var/lib and /var/backups are an empty read-only tmpfs: no other extension's data, abox's state, final backups,
// credential key or web state is visible; own data folders are bound back (read-only for a check), dpkg's database for
// hooks and checks. ReadWritePaths= is never written: it does not reach under a tmpfs.
func TestTheSandboxIsAnAllowList(t *testing.T) {
	m, s := helloSandbox(t, "")
	check := s
	check.Check = true
	for _, c := range []struct {
		name               string
		props              []string
		binds, readOnly    string
		dpkg, dataReadOnly bool
	}{
		{"hook", SandboxProfile(m, s), "-/run/hello /var/lib/hello /var/backups/hello/db", "", true, false},
		{"service", serviceLines(m, s, false), "-/run/hello -/var/lib/hello -/var/backups/hello/db", "", false, false},
		{"check", SandboxProfile(m, check), "-/run/hello", "-/var/lib/hello -/var/backups/hello/db", true, true},
	} {
		if got := prop(c.props, "TemporaryFileSystem"); got != "/run:ro /etc/abox:ro /var/lib:ro /var/backups:ro /var/log/abox:ro" {
			t.Errorf("%s: TemporaryFileSystem=%s", c.name, got)
		}
		if got := prop(c.props, "BindPaths"); got != c.binds {
			t.Errorf("%s: BindPaths=%s, want %s", c.name, got, c.binds)
		}
		ro := prop(c.props, "BindReadOnlyPaths")
		if strings.Contains(ro, " -/var/lib/dpkg") != c.dpkg {
			t.Errorf("%s: BindReadOnlyPaths=%s (the package database: %v)", c.name, ro, c.dpkg)
		}
		if c.dataReadOnly && !strings.HasSuffix(ro, " "+c.readOnly) {
			t.Errorf("%s: BindReadOnlyPaths=%s, want its data %s", c.name, ro, c.readOnly)
		}
		if !c.dataReadOnly && strings.Contains(ro, "/var/lib/hello") {
			t.Errorf("%s: its data read-only: %s", c.name, ro)
		}
		for _, p := range c.props {
			if strings.HasPrefix(p, "ReadWritePaths=") {
				t.Errorf("%s: %s", c.name, p)
			}
		}
		hidden := prop(c.props, "InaccessiblePaths")
		for _, gone := range []string{"/var/lib/systemd/credential.secret", "/var/lib/abox-web"} {
			if strings.Contains(hidden, gone) {
				t.Errorf("%s: %s is hidden by name, the tmpfs covers it: %s", c.name, gone, hidden)
			}
		}
		for _, kept := range []string{"-/etc/credstore.encrypted -/etc/credstore -/etc/shadow", "-/etc/sudoers.d -/srv/abox"} {
			if !strings.Contains(hidden, kept) {
				t.Errorf("%s: InaccessiblePaths=%s, want %s", c.name, hidden, kept)
			}
		}
	}

	s.P.StateDir, s.P.LogDir = "/srv/abox-state", "/var/backups/abox-logs"
	if got := prop(SandboxProfile(m, s), "TemporaryFileSystem"); got != "/run:ro /etc/abox:ro /var/lib:ro /var/backups:ro /srv/abox-state:ro" {
		t.Errorf("an override's state: TemporaryFileSystem=%s", got)
	}
}

func TestTheHostsPartOfTheSandbox(t *testing.T) {
	m, s := helloSandbox(t, "")
	for name, text := range map[string]string{"hook": strings.Join(SandboxProfile(m, s), "\n") + "\n",
		"service": strings.Join(serviceLines(m, s, false), "\n") + "\n"} {
		if !strings.Contains(text, "\nPrivatePIDs=yes\n") {
			t.Errorf("%s: no PrivatePIDs=yes:\n%s", name, text)
		}
		if !strings.Contains(text, " -/srv/abox -/srv/abox-agent -/home/admin\n") {
			t.Errorf("%s: the homes are not hidden by name:\n%s", name, text)
		}
	}
	if got := SandboxProfile(m, s); !slices.Contains(got, "UMask=0077") || slices.ContainsFunc(got, func(p string) bool { return p == "UMask=0022" }) {
		t.Errorf("the hook's umask: %q", got)
	}
	s.Host = SandboxHost{}
	for name, text := range map[string]string{"hook": strings.Join(SandboxProfile(m, s), "\n"), "service": strings.Join(serviceLines(m, s, false), "\n")} {
		if strings.Contains(text, "PrivatePIDs") {
			t.Errorf("%s: PrivatePIDs= on a host without it:\n%s", name, text)
		}
	}
}

// Ordinary syscalls only; no network for a hook; a networked service reaches nothing on the loopback but resolved's
// stubs, nothing link-local or multicast; the private network needs no address rule.
func TestTheSandboxFiltersSystemCallsAndAddresses(t *testing.T) {
	m, s := helloSandbox(t, "")
	for name, c := range map[string]struct {
		props   []string
		network bool
	}{"hook": {SandboxProfile(m, s), false}, "service": {serviceLines(m, s, false), false}, "networked service": {serviceLines(m, s, true), true}} {
		for _, p := range SandboxSyscalls {
			if !slices.Contains(c.props, p) {
				t.Errorf("%s: %s missing:\n%q", name, p, c.props)
			}
		}
		deny, allow := prop(c.props, "IPAddressDeny"), prop(c.props, "IPAddressAllow")
		switch {
		case c.network && (deny != closedList || allow != ""):
			t.Errorf("a %s: deny %q allow %q", name, deny, allow)
		case !c.network && (deny != "" || allow != "" || !slices.Contains(c.props, "PrivateNetwork=yes")):
			t.Errorf("an offline %s: %q", name, c.props)
		}
	}
}

// systemd-run (259) takes only addresses and prefixes in IPAddress*=, not unit-file names: a networked hook with one
// fails to start.
func TestTheAddressRulesAreNumeric(t *testing.T) {
	for _, a := range slices.Concat(box.OwnRanges, box.LANRanges, SandboxStubs) {
		if _, err := netip.ParsePrefix(a); err != nil {
			if _, err := netip.ParseAddr(a); err != nil {
				t.Errorf("%q is not an address or a prefix", a)
			}
		}
	}
}

func prop(props []string, key string) string {
	for _, p := range props {
		if v, ok := strings.CutPrefix(p, key+"="); ok {
			return v
		}
	}
	return ""
}

func TestLoopbackResolvers(t *testing.T) {
	conf := "# comment\nnameserver 127.0.0.53\nnameserver 127.0.0.1\nnameserver 192.168.1.1\nnameserver ::1\n" +
		"nameserver 127.0.0.54\nnameserver fe80::1%eth0\noptions edns0\nsearch lan\n"
	if got := LoopbackResolvers(conf); !slices.Equal(got, []string{"127.0.0.1", "::1"}) {
		t.Errorf("%q", got)
	}
	if got := LoopbackResolvers("nameserver 127.0.0.53\noptions edns0 trust-ad\n"); got != nil {
		t.Errorf("systemd-resolved's stub: %q", got)
	}
}

// The bounding set closes /proc/1/root: never the full set, given once. No CAP_SETUID/SETGID (another uid's
// /proc/PID/environ) and no CAP_KILL (signalling agentd or the harness server).
func TestTheBoundingSetIsPinned(t *testing.T) {
	want := "CAP_CHOWN CAP_DAC_OVERRIDE CAP_DAC_READ_SEARCH CAP_FOWNER CAP_FSETID CAP_NET_BIND_SERVICE"
	m, s := helloSandbox(t, "")
	for _, props := range [][]string{SandboxProfile(m, s), serviceLines(m, s, false)} {
		var sets []string
		for _, p := range props {
			if v, ok := strings.CutPrefix(p, "CapabilityBoundingSet="); ok {
				sets = append(sets, v)
			}
		}
		if len(sets) != 1 || sets[0] != want {
			t.Errorf("bounding sets %q, want %q", sets, want)
		}
		for _, v := range sets {
			for _, c := range []string{"CAP_SYS_ADMIN", "CAP_SYS_PTRACE", "CAP_SYS_MODULE", "CAP_SYS_RAWIO", "CAP_MKNOD", "CAP_BPF", "CAP_SETUID", "CAP_SETGID", "CAP_KILL"} {
				if strings.Contains(v, c) {
					t.Errorf("the bounding set holds %s: %q", c, v)
				}
			}
		}
	}
}

func TestTheSandboxPathsAreTheBoxs(t *testing.T) {
	m, s := helloSandbox(t, "/r")
	s.Dump = "/r/var/lib/abox/upgrades/x/ext/hello"
	for _, p := range SandboxProfile(m, s) {
		_, v, _ := strings.Cut(p, "=")
		for _, w := range strings.Fields(v) {
			w = strings.TrimSuffix(strings.TrimPrefix(w, "-"), ":ro")
			if !strings.HasPrefix(w, "/") || w == s.Dump+":"+SandboxDump {
				continue
			}
			if !strings.HasPrefix(w, "/r/") {
				t.Errorf("%s: %q is not under the box's root", p, w)
			}
		}
	}
}

func TestAnOutsideDataDirIsAPlainPath(t *testing.T) {
	for _, d := range []string{"/var/lib/hello/a b", "/var/lib/hello/50%", "/var/lib/hello/a:b", `/var/lib/hello/"x"`, "/var/lib/hello/x'"} {
		files := outsideHello()
		files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"/var/lib/hello"`, strconvQuote(d), 1))
		_, problems := loadOutside(t, files)
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, "is not a plain path") }) {
			t.Errorf("%s: %q", d, problems)
		}
	}
}

func strconvQuote(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

// SandboxOf reads no record: another extension's add, remove or purge changes no word of m's units, which name only m's
// data folders.
func TestSandboxOfIgnoresOtherExtensions(t *testing.T) {
	m, want := helloSandbox(t, "/r")
	m.Dir = want.Tree
	got := SandboxOf(want.P, m, want.Host)
	if got.Tree != want.Tree || got.Dump != "" || got.Check || !slices.Equal(got.Host.Homes, want.Host.Homes) ||
		!got.Host.PrivatePIDs || !slices.Equal(got.DataDirs, want.DataDirs) {
		t.Errorf("SandboxOf = %+v\nwant %+v", got, want)
	}
	own := append(slices.Clone(want.DataDirs), want.Tree, "/r/var/lib/dpkg", "/r/var/lib", "/r/var/backups")
	for name, props := range map[string][]string{"hook": SandboxProfile(m, got), "service": serviceLines(m, got, true)} {
		for _, p := range props {
			_, v, _ := strings.Cut(p, "=")
			for _, w := range strings.Fields(v) {
				w = strings.TrimSuffix(strings.TrimPrefix(w, "-"), ":ro")
				if (strings.HasPrefix(w, "/r/var/lib/") || strings.HasPrefix(w, "/r/var/backups/")) && !slices.Contains(own, w) {
					t.Errorf("%s: %s names %s, not its own", name, p, w)
				}
			}
		}
	}
}

// A harness's command checks read its render's config folder, hidden by the configuration tmpfs: the check's sandbox
// binds it back read-only (without it the doctor found the policy missing and an upgrade rolled back). Hooks and other
// checks do not.
func TestAHarnessCheckSeesItsConfigFolder(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "stubharness", "stubharness", ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	h, err := Parse(data, "stubharness")
	if err != nil {
		t.Fatal(err)
	}
	h.Origin = OriginAbox
	p := boxPaths(t, "/r")
	dir := "-" + HarnessConfigDir(p, h.ID)
	if dir != "-/r/etc/abox/stubharness" {
		t.Fatalf("HarnessConfigDir = %s", dir)
	}
	check := SandboxOf(p, h, SandboxHost{})
	check.Check = true
	if ro := strings.Fields(prop(SandboxProfile(h, check), "BindReadOnlyPaths")); !slices.Contains(ro, dir) {
		t.Errorf("the harness's check: BindReadOnlyPaths=%s, want %s", ro, dir)
	}
	if ro := prop(SandboxProfile(h, SandboxOf(p, h, SandboxHost{})), "BindReadOnlyPaths"); strings.Contains(ro, "/etc/abox/stubharness") {
		t.Errorf("the harness's hook: BindReadOnlyPaths=%s", ro)
	}
	m, s := helloSandbox(t, "/r")
	s = SandboxOf(s.P, m, s.Host)
	s.Check = true
	if ro := prop(SandboxProfile(m, s), "BindReadOnlyPaths"); strings.Contains(ro, "/etc/abox/hello") {
		t.Errorf("another extension's check: BindReadOnlyPaths=%s", ro)
	}
}

// systemd binds nothing into a home that ProtectHome=yes or InaccessiblePaths= hides (systemd 259: the copy is simply
// absent). A check with copies gets ProtectHome=tmpfs and the home they go into left out of InaccessiblePaths=; every
// other home stays hidden, and a check without copies keeps ProtectHome=yes and every home hidden.
func TestACheckSeesTheFilesItReads(t *testing.T) {
	m, s := helloSandbox(t, "")
	s.Check = true
	s.Host.Homes = []string{"/srv/abox", "/home/abox-agents", "/home/admin"}
	plain := SandboxProfile(m, s)
	if !slices.Contains(plain, "ProtectHome=yes") || !strings.Contains(prop(plain, "InaccessiblePaths"), "-/home/abox-agents") {
		t.Errorf("a check without copies: %s", strings.Join(plain, "\n"))
	}
	s.Reads = []string{"/var/lib/abox/.check-reads-1/0:/home/abox-agents/.claude/settings.json"}
	got := SandboxProfile(m, s)
	if !slices.Contains(got, "ProtectHome=tmpfs") || slices.Contains(got, "ProtectHome=yes") {
		t.Errorf("a check with copies: %s", strings.Join(got, "\n"))
	}
	hidden := strings.Fields(prop(got, "InaccessiblePaths"))
	if slices.Contains(hidden, "-/home/abox-agents") || !slices.Contains(hidden, "-/home/admin") || !slices.Contains(hidden, "-/srv/abox") {
		t.Errorf("InaccessiblePaths=%s: want the agents' home shown, the others hidden", hidden)
	}
	if ro := strings.Fields(prop(got, "BindReadOnlyPaths")); !slices.Contains(ro, s.Reads[0]) {
		t.Errorf("BindReadOnlyPaths=%s", ro)
	}
	// a home the tmpfs does not cover stays hidden, and the check keeps ProtectHome=yes
	s.Host.Homes = []string{"/srv/abox-agents"}
	s.Reads = []string{"/var/lib/abox/.check-reads-1/0:/srv/abox-agents/.claude/settings.json"}
	if got := SandboxProfile(m, s); !slices.Contains(got, "ProtectHome=yes") || !strings.Contains(prop(got, "InaccessiblePaths"), "-/srv/abox-agents") {
		t.Errorf("a home outside /home: %s", strings.Join(got, "\n"))
	}
}
