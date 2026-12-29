package diag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// gatewayBox: the gateway's unit and its socket, its sealed secret, root's fingerprint of sealed and the person's copy
// of person, and root's listener on 127.0.0.1:49383 (0xC0E7).
func gatewayBox(t *testing.T, w *doctorWorld, sealed, person string, active int) {
	t.Helper()
	gatewayBoxSocket(t, w, sealed, person, active, 0)
}

// gatewayBoxSocket is gatewayBox with the socket's is-active exit code.
func gatewayBoxSocket(t *testing.T, w *doctorWorld, sealed, person string, active, socketActive int) {
	t.Helper()
	w.run.On("systemctl", "is-enabled", "--quiet", box.GatewayUnit)
	w.run.On("systemctl", "is-active", "--quiet", box.GatewayUnit).Exits(active)
	w.run.On("systemctl", "is-enabled", "--quiet", box.GatewaySocketUnit)
	w.run.On("systemctl", "is-active", "--quiet", box.GatewaySocketUnit).Exits(socketActive)
	for path, content := range map[string]string{
		filepath.Join(w.p.Systemd, box.GatewayUnit):                                   "[Unit]\n",
		filepath.Join(w.p.Systemd, box.GatewaySocketUnit):                             "[Socket]\n",
		filepath.Join(w.p.Credstore, box.CredentialFile(box.GatewaySecretCredential)): "sealed\n",
		box.GatewayFingerprintFile(w.p):                                               string(box.GatewayFingerprint([]byte(sealed))),
		filepath.Join(w.devHome(), box.GatewayCredentialsFile):                        string(box.GatewayStoreLine("abox-dev", []byte(person))),
		filepath.Join(w.root, "proc", "net", "tcp"): "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
			"   0: 0100007F:C0E7 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 12345 1 0000000000000000 100 0 0 10 0\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCheckGateway(t *testing.T) {
	const sec, other = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"
	w := newDoctorWorld(t)
	gatewayBox(t, w, sec, sec, 0)
	wantChecks(t, w.checkup((*Doctor).checkGateway).Checks,
		ok("gateway", "active on 127.0.0.1:49383, its secret sealed and the same in the person's .git-credentials (0600)"))

	w = newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkGateway).Checks,
		fail("gateway", "abox-gateway.service is missing. Run sudo abox upgrade to make the gateway again"))

	// a tree without an instance manifest has no person's account: no line, as the dev account's
	w = newDoctorWorld(t)
	if err := os.Remove(w.p.Instance); err != nil {
		t.Fatal(err)
	}
	if got := w.checkup((*Doctor).checkGateway).Checks; len(got) != 0 {
		t.Errorf("a tree without a manifest: %+v", got)
	}

	w = newDoctorWorld(t)
	gatewayBox(t, w, sec, sec, 3)
	wantChecks(t, w.checkup((*Doctor).checkGateway).Checks,
		fail("gateway", "abox-gateway.service is not enabled and active. Run sudo abox upgrade to make the gateway again, and sudo journalctl -u abox-gateway to see why it stopped"))

	w = newDoctorWorld(t)
	gatewayBox(t, w, sec, other, 0)
	got := w.checkup((*Doctor).checkGateway)
	wantChecks(t, got.Checks, fail("gateway", w.devHome()+"/.git-credentials holds another secret than the sealed one. Run sudo abox upgrade to make the gateway again"))
	for _, c := range got.Checks {
		if strings.Contains(c.Detail, sec) || strings.Contains(c.Detail, other) {
			t.Errorf("a value is printed: %q", c.Detail)
		}
	}
	if strings.Contains(w.out.String()+w.err.String(), sec) || strings.Contains(w.out.String()+w.err.String(), other) {
		t.Error("a value is in the output")
	}

	w = newDoctorWorld(t)
	gatewayBox(t, w, sec, sec, 0)
	if err := os.Chmod(filepath.Join(w.devHome(), box.GatewayCredentialsFile), 0o644); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkGateway).Checks,
		fail("gateway", w.devHome()+"/.git-credentials is mode 644, not 600. Run sudo abox upgrade to make the gateway again"))
}

// A test root with no TCP table (the replays' worlds) skips the listening probe, and still compares the copies.
func TestCheckGatewayWithoutATCPTable(t *testing.T) {
	const sec, other = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"
	for _, c := range []struct {
		person string
		want   Check
	}{
		{sec, ok("gateway", "unit active, its secret sealed and the same in the person's .git-credentials (0600); live probe skipped (test mode)")},
		{other, fail("gateway", "")},
	} {
		w := newDoctorWorld(t)
		gatewayBox(t, w, sec, c.person, 0)
		if err := os.Remove(filepath.Join(w.root, "proc", "net", "tcp")); err != nil {
			t.Fatal(err)
		}
		got := w.checkup((*Doctor).checkGateway).Checks
		if c.want.Detail == "" {
			if len(got) != 1 || got[0].Status != c.want.Status {
				t.Errorf("another secret: %+v", got)
			}
			continue
		}
		wantChecks(t, got, c.want)
	}
}

// The gateway's port is root's systemd's: the line fails without the socket, with the socket stopped, and when another
// account's process holds the port.
func TestCheckGatewaysSocket(t *testing.T) {
	const sec = "0123456789abcdef0123456789abcdef"
	w := newDoctorWorld(t)
	gatewayBox(t, w, sec, sec, 0)
	if err := os.Remove(filepath.Join(w.p.Systemd, box.GatewaySocketUnit)); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkGateway).Checks,
		fail("gateway", "abox-gateway.socket is missing, so nothing holds the gateway's port while the gateway is down. Run sudo abox upgrade to make the gateway again"))

	w = newDoctorWorld(t)
	gatewayBoxSocket(t, w, sec, sec, 0, 3)
	wantChecks(t, w.checkup((*Doctor).checkGateway).Checks,
		fail("gateway", "abox-gateway.socket is not enabled and active. Run sudo abox upgrade to make the gateway again"))

	w = newDoctorWorld(t)
	gatewayBox(t, w, sec, sec, 0)
	table := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 0100007F:C0E7 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1001        0 12345 1 0000000000000000 100 0 0 10 0\n"
	if err := os.WriteFile(filepath.Join(w.root, "proc", "net", "tcp"), []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkGateway).Checks,
		fail("gateway", "127.0.0.1:49383 is held by uid 1001, not by root's abox-gateway.socket. Stop that process, then run sudo systemctl restart abox-gateway.socket"))
}
