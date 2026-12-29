package apply

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// gatewayRunner seals in the clear (the test reads both copies), and keeps the gateway's unit active once restarted.
type gatewayRunner struct {
	sys.Runner
	active bool
	calls  []string
	fail   string // a call that fails (its start)
}

func (r *gatewayRunner) Run(_ context.Context, c sys.Cmd) (sys.Result, error) {
	call := c.Name + " " + strings.Join(c.Args, " ")
	r.calls = append(r.calls, call)
	if r.fail != "" && strings.HasPrefix(call, r.fail) {
		return sys.Result{ExitCode: 1}, nil
	}
	switch c.Name {
	case "systemd-creds":
		if len(c.Args) > 0 && c.Args[0] == "encrypt" && c.Stdin != nil {
			data, _ := io.ReadAll(c.Stdin)
			return sys.Result{}, os.WriteFile(c.Args[len(c.Args)-1], data, 0o600)
		}
	case "systemctl":
		if slices.Contains(c.Args, "is-active") && !r.active {
			return sys.Result{ExitCode: 3}, nil
		}
		if slices.Contains(c.Args, "restart") {
			r.active = true
		}
	}
	return sys.Result{}, nil
}

func (r *gatewayRunner) did(call string) bool {
	return slices.ContainsFunc(r.calls, func(c string) bool { return strings.HasPrefix(c, call) })
}

type gatewayWorld struct {
	*world
	r    *gatewayRunner
	home string
}

func newGatewayWorld(t *testing.T) *gatewayWorld {
	t.Helper()
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"))
	g := &gatewayWorld{world: w, r: &gatewayRunner{}, home: filepath.Join(w.root, "home", "abox-dev")}
	w.env["ABOX_DEV_HOME"], w.env["ABOX_DEV_UID_NUM"] = g.home, "1003"
	for _, dir := range []string{g.home, w.b.P.StateDir, w.b.P.Credstore} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w.b.S.Runner, w.b.Store.Runner = g.r, g.r
	return g
}

func (g *gatewayWorld) person(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join(g.home, box.GatewayCredentialsFile)
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != 0o600 || !info.Mode().IsRegular() {
		t.Fatalf("the person's copy: %v %v", info, err)
	}
	data, _ := os.ReadFile(path)
	sec, ok := box.GatewaySecretIn(data, "abox-dev")
	if !ok || len(sec) != 64 {
		t.Fatalf("the person's copy is not the store line (%d bytes)", len(data))
	}
	sealed, err := os.ReadFile(g.b.Store.File(box.GatewaySecretCredential))
	if err != nil || !bytes.Equal(sealed, sec) {
		t.Fatalf("the sealed copy is not the person's: %v", err)
	}
	fingerprint, _ := os.ReadFile(box.GatewayFingerprintFile(g.b.P))
	if !box.GatewayFingerprintMatches(fingerprint, sec) {
		t.Fatal("root's fingerprint is not the secret's")
	}
	return append([]byte(nil), sec...)
}

func (g *gatewayWorld) noLeak(t *testing.T, sec []byte) {
	t.Helper()
	all := g.out.String() + g.err.String() + strings.Join(g.r.calls, "\n")
	if strings.Contains(all, string(sec)) {
		t.Fatal("the secret is in the output or an argument")
	}
}

func TestTheGatewayConvergesOnAFreshBoxThenStays(t *testing.T) {
	g := newGatewayWorld(t)
	if err := g.b.ConvergeGateway(); err != nil {
		t.Fatalf("%v %s", err, g.err.String())
	}
	sec := g.person(t)
	unit, err := os.ReadFile(filepath.Join(g.b.P.Systemd, box.GatewayUnit))
	if err != nil {
		t.Fatal(err)
	}
	text := string(unit)
	for _, want := range []string{
		"\nUser=" + g.b.P.User + "\n", "\nGroup=" + g.b.P.Group + "\n", "\nSupplementaryGroups=abox-repo-host-1\n",
		"\nExecStart=" + g.b.P.Tree + "/bin/abox gateway serve\n",
		"\nEnvironment=" + box.GatewayDevUserEnv + "=abox-dev\n", "\nEnvironment=" + box.GatewayDevUIDEnv + "=1003\n",
		"\nLoadCredentialEncrypted=" + box.GatewaySecretCredential + ":" + g.b.Store.File(box.GatewaySecretCredential) + "\n",
		"\nLogsDirectory=abox-gateway\n", "\nProtectSystem=strict\n", "\nProtectHome=yes\n", "\nCapabilityBoundingSet=\n",
		"\nRestrictAddressFamilies=AF_UNIX AF_INET AF_INET6\n", "\nSyslogIdentifier=abox-gateway\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the unit has no %q:\n%s", want, text)
		}
	}
	for _, banned := range []string{"__ABOX_", "\nPrivateNetwork=", "AmbientCapabilities=CAP", string(sec)} {
		if strings.Contains(text, banned) {
			t.Errorf("the unit holds %q", banned)
		}
	}
	if filepath.Dir(box.GatewayAuditFile(g.b.P)) != filepath.Join(g.b.P.Root, "var", "log", "abox-gateway") {
		t.Errorf("the audit is not in the unit's LogsDirectory: %s", box.GatewayAuditFile(g.b.P))
	}
	if !g.r.did("systemctl restart " + box.GatewayUnit) {
		t.Errorf("not started: %v", g.r.calls)
	}
	in, _ := box.LoadInstance(g.b.S.FS, g.b.P.Instance)
	if !slices.Contains(in.Units, box.GatewayUnit) {
		t.Errorf("the unit is not recorded: %v", in.Units)
	}
	g.noLeak(t, sec)

	g.r.calls = nil
	if err := g.b.ConvergeGateway(); err != nil {
		t.Fatal(err)
	}
	if again := g.person(t); !bytes.Equal(again, sec) || g.r.did("systemd-creds encrypt") || g.r.did("systemctl restart") {
		t.Errorf("a second run changed something: %v", g.r.calls)
	}
}

func TestAMissingPersonsCopyRemakesBoth(t *testing.T) {
	for _, spoil := range []func(g *gatewayWorld) error{
		func(g *gatewayWorld) error { return os.Remove(filepath.Join(g.home, box.GatewayCredentialsFile)) },
		func(g *gatewayWorld) error { return os.Remove(box.GatewayFingerprintFile(g.b.P)) },
		func(g *gatewayWorld) error {
			return os.WriteFile(filepath.Join(g.home, box.GatewayCredentialsFile), box.GatewayStoreLine("abox-dev", []byte("other")), 0o600)
		},
		func(g *gatewayWorld) error { return os.Chmod(filepath.Join(g.home, box.GatewayCredentialsFile), 0o644) },
	} {
		g := newGatewayWorld(t)
		if err := g.b.ConvergeGateway(); err != nil {
			t.Fatal(err)
		}
		first := g.person(t)
		if err := spoil(g); err != nil {
			t.Fatal(err)
		}
		g.r.calls = nil
		if err := g.b.ConvergeGateway(); err != nil {
			t.Fatal(err)
		}
		second := g.person(t)
		if bytes.Equal(first, second) || !g.r.did("systemctl restart "+box.GatewayUnit) {
			t.Errorf("not a new secret, or not restarted: %v", g.r.calls)
		}
		g.noLeak(t, second)
	}
}

// A test root without the person's home (a suite that runs the services step alone) gets no gateway and a warning;
// a box (owners) without the person's account refuses.
func TestNoPersonsHomeMakesNoGateway(t *testing.T) {
	g := newGatewayWorld(t)
	if err := os.Remove(g.home); err != nil {
		t.Fatal(err)
	}
	if err := g.b.ConvergeGateway(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(g.err.String()+g.out.String(), "did not make the git gateway") {
		t.Errorf("no warning: %q", g.err.String()+g.out.String())
	}
	for _, path := range []string{filepath.Join(g.b.P.Systemd, box.GatewayUnit), g.b.Store.File(box.GatewaySecretCredential),
		box.GatewayFingerprintFile(g.b.P)} {
		if _, err := os.Lstat(path); err == nil {
			t.Errorf("%s was made", path)
		}
	}
	g.b.Owners = true
	delete(g.env, "ABOX_DEV_UID_NUM")
	if err := g.b.ConvergeGateway(); err == nil || !strings.Contains(err.Error(), "has no uid") {
		t.Errorf("a box without the person's account: %v", err)
	}
}

// A new abox binary restarts the gateway's service, not its socket; the same binary restarts nothing; a box whose
// gateway has no stamp restarts it once.
func TestANewBinaryRestartsTheGateway(t *testing.T) {
	g := newGatewayWorld(t)
	bin := filepath.Join(g.b.P.Bin, "abox")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	install := func(text string) {
		if err := os.WriteFile(bin, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	converge := func() {
		t.Helper()
		g.r.calls = nil
		if err := g.b.ConvergeGateway(); err != nil {
			t.Fatalf("%v %s", err, g.err.String())
		}
	}
	install("abox 1.2.3")
	converge()
	if !g.r.did("systemctl restart " + box.GatewayUnit) {
		t.Fatalf("a fresh box did not start the gateway: %v", g.r.calls)
	}
	for _, c := range []struct {
		name, binary string
		removeStamp  bool
		restart      bool
	}{
		{name: "the same binary", binary: "abox 1.2.3"},
		{name: "a new binary", binary: "abox 1.2.4", restart: true},
		{name: "the new binary again", binary: "abox 1.2.4"},
		{name: "no stamp", binary: "abox 1.2.4", removeStamp: true, restart: true},
		{name: "after the stamp is written", binary: "abox 1.2.4"},
	} {
		install(c.binary)
		if c.removeStamp {
			if err := os.Remove(box.GatewayBinaryFile(g.b.P)); err != nil {
				t.Fatal(err)
			}
		}
		converge()
		if got := g.r.did("systemctl restart " + box.GatewayUnit); got != c.restart {
			t.Errorf("%s: the gateway restarted %v, want %v: %v", c.name, got, c.restart, g.r.calls)
		}
		if g.r.did("systemctl restart "+box.GatewaySocketUnit) || g.r.did("systemd-creds encrypt") {
			t.Errorf("%s: the socket restarted or the secret changed: %v", c.name, g.r.calls)
		}
	}
	stamp, err := os.ReadFile(box.GatewayBinaryFile(g.b.P))
	if err != nil || !bytes.Equal(stamp, g.b.binaryStamp()) {
		t.Errorf("the stamp is not the binary's: %q %v", stamp, err)
	}
}

// A converge that fails between the new binary and the gateway's restart (systemd's reload, the restart itself) leaves
// the old stamp, so the next converge restarts the gateway on the new binary.
func TestAFailedRestartKeepsTheOldStamp(t *testing.T) {
	for _, fail := range []string{"systemctl daemon-reload", "systemctl restart " + box.GatewayUnit} {
		g := newGatewayWorld(t)
		bin := filepath.Join(g.b.P.Bin, "abox")
		if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bin, []byte("abox 1.2.3"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := g.b.ConvergeGateway(); err != nil {
			t.Fatal(err)
		}
		old, _ := os.ReadFile(box.GatewayBinaryFile(g.b.P))
		if err := os.WriteFile(bin, []byte("abox 1.2.4"), 0o755); err != nil {
			t.Fatal(err)
		}
		g.b.systemdCurrent = false
		g.r.fail, g.r.calls = fail, nil
		_ = g.b.ConvergeGateway() // the reload's error returns; the restart's warns
		if now, _ := os.ReadFile(box.GatewayBinaryFile(g.b.P)); !bytes.Equal(now, old) {
			t.Errorf("%s failed: the stamp moved to the new binary's", fail)
		}
		g.r.fail, g.r.calls = "", nil
		if err := g.b.ConvergeGateway(); err != nil {
			t.Fatal(err)
		}
		if !g.r.did("systemctl restart " + box.GatewayUnit) {
			t.Errorf("%s failed: the next converge did not restart the gateway: %v", fail, g.r.calls)
		}
		if now, _ := os.ReadFile(box.GatewayBinaryFile(g.b.P)); !bytes.Equal(now, g.b.binaryStamp()) {
			t.Errorf("%s failed: the stamp is not the new binary's after the restart", fail)
		}
	}
}
