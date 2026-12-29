package apply

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// With no manifest yet (a first install) there is no repository secret: a no-op, not an error.
func TestTheProxyConvergesWithNoManifest(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"))
	if err := os.Remove(w.b.P.Instance); err != nil {
		t.Fatal(err)
	}
	if err := w.b.ConvergeSecretsProxy(false); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
}

func newProxyWorld(t *testing.T) *gatewayWorld {
	t.Helper()
	g := newGatewayWorld(t)
	rec := box.RepoSecret{Repo: "acme/web", Name: "STRIPE_SECRET_KEY", Class: box.ClassSecret, Hosts: []string{"api.stripe.com"},
		Credential: box.RepoSecretCredential("acme/web", "STRIPE_SECRET_KEY"), Placeholder: "sk_test_ABOXPH" + strings.Repeat("a", 32)}
	if err := g.b.Record(func(in *box.Instance) error { in.RepoSecrets = []box.RepoSecret{rec}; return nil }); err != nil {
		t.Fatal(err)
	}
	g.r.calls = nil
	return g
}

// The proxy's port is held by root's systemd: the socket is written, recorded and started before the proxy.
func TestTheSecretsProxysSocketHoldsItsPort(t *testing.T) {
	g := newProxyWorld(t)
	if err := g.b.ConvergeSecretsProxy(true); err != nil {
		t.Fatalf("%v %s", err, g.err.String())
	}
	socket, _ := os.ReadFile(filepath.Join(g.b.P.Systemd, box.SecretsProxySocketUnit))
	for _, want := range []string{"\nListenStream=" + box.SecretsProxyAddr() + "\n", "\nService=" + box.SecretsProxyUnit + "\n", "\nAccept=no\n"} {
		if !strings.Contains(string(socket), want) {
			t.Errorf("the socket has no %q:\n%s", want, socket)
		}
	}
	unit, _ := os.ReadFile(filepath.Join(g.b.P.Systemd, box.SecretsProxyUnit))
	for _, want := range []string{"\nRequires=" + box.SecretsProxySocketUnit + "\n", "\nStartLimitIntervalSec=0\n"} {
		if !strings.Contains(string(unit), want) {
			t.Errorf("the service has no %q", want)
		}
	}
	started, restarted := slices.Index(g.r.calls, "systemctl restart "+box.SecretsProxySocketUnit), slices.Index(g.r.calls, "systemctl restart "+box.SecretsProxyUnit)
	if started < 0 || restarted < started {
		t.Errorf("not the socket, then the proxy: %q", g.r.calls)
	}
	if in, _ := box.LoadInstance(g.b.S.FS, g.b.P.Instance); !slices.Contains(in.Units, box.SecretsProxySocketUnit) {
		t.Errorf("the socket is not recorded: %v", in.Units)
	}

	// another secret restarts the proxy, never the socket: the port stays held
	g.r.calls = nil
	if err := g.b.ConvergeSecretsProxy(true); err != nil {
		t.Fatal(err)
	}
	if !g.r.did("systemctl restart "+box.SecretsProxyUnit) || g.r.did("systemctl restart "+box.SecretsProxySocketUnit) || g.r.did("systemctl stop") {
		t.Errorf("a changed secret: %q", g.r.calls)
	}
}

// With the port taken, no command is pointed at whoever holds it: the environment is not there, and the error names the
// account.
func TestATakenProxyPortLeavesNoEnvironment(t *testing.T) {
	g := newProxyWorld(t)
	if err := g.b.ConvergeSecretsProxy(true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(box.ProxyEnvFile(g.b.P)); err != nil {
		t.Fatal(err)
	}
	table := filepath.Join(g.b.P.Root, "proc", "net", "tcp")
	if err := os.MkdirAll(filepath.Dir(table), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(table, []byte("  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"+
		"   0: 0100007F:C0E6 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1002        0 12345 1 0000000000000000 100 0 0 10 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	g.r.active, g.r.calls, g.r.fail = false, nil, "systemctl restart "+box.SecretsProxySocketUnit
	err := g.b.ConvergeSecretsProxy(true)
	if err == nil || !strings.Contains(err.Error(), "uid 1002 holds the secrets proxy's port 127.0.0.1:49382") {
		t.Errorf("a taken port: %v", err)
	}
	if _, err := os.Stat(box.ProxyEnvFile(g.b.P)); err == nil {
		t.Error("the environment still names the port")
	}
	if g.r.did("systemctl restart " + box.SecretsProxyUnit) {
		t.Errorf("the proxy started without its socket: %q", g.r.calls)
	}
}
