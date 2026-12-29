package apply

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// The gateway's port is held by root's systemd: the socket is written, recorded and started before the gateway, and the
// gateway that bound the port itself stops first, so the socket can bind it.
func TestTheGatewaysSocketHoldsItsPort(t *testing.T) {
	g := newGatewayWorld(t)
	if err := g.b.ConvergeGateway(); err != nil {
		t.Fatalf("%v %s", err, g.err.String())
	}
	data, err := os.ReadFile(filepath.Join(g.b.P.Systemd, box.GatewaySocketUnit))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\nListenStream=127.0.0.1:49383\n", "\nService=abox-gateway.service\n", "\nAccept=no\n",
		"\nIPAddressDeny=any\n", "\nIPAddressAllow=127.0.0.0/8 ::1\n", "\nWantedBy=sockets.target\n"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the socket has no %q:\n%s", want, data)
		}
	}
	unit, _ := os.ReadFile(filepath.Join(g.b.P.Systemd, box.GatewayUnit))
	for _, want := range []string{"\nRequires=abox-gateway.socket\n", "\nAfter=network-online.target abox-gateway.socket\n"} {
		if !strings.Contains(string(unit), want) {
			t.Errorf("the service has no %q", want)
		}
	}
	stop := slices.Index(g.r.calls, "systemctl stop "+box.GatewayUnit)
	socket := slices.Index(g.r.calls, "systemctl enable --now "+box.GatewaySocketUnit)
	restart := slices.Index(g.r.calls, "systemctl restart "+box.GatewayUnit)
	if stop < 0 || socket < stop || restart < socket {
		t.Errorf("not stop, then the socket, then the gateway: %q", g.r.calls)
	}
	if in, _ := box.LoadInstance(g.b.S.FS, g.b.P.Instance); !slices.Contains(in.Units, box.GatewaySocketUnit) {
		t.Errorf("the socket is not recorded: %v", in.Units)
	}

	// a changed unit restarts the gateway, never the socket: the port stays held
	if err := os.WriteFile(filepath.Join(g.b.P.Systemd, box.GatewayUnit), []byte("[Unit]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	g.r.calls = nil
	if err := g.b.ConvergeGateway(); err != nil {
		t.Fatal(err)
	}
	if !g.r.did("systemctl restart "+box.GatewayUnit) || slices.ContainsFunc(g.r.calls, func(c string) bool {
		return strings.Contains(c, box.GatewaySocketUnit) && !strings.HasPrefix(c, "systemctl is-active")
	}) || g.r.did("systemctl stop") {
		t.Errorf("a changed unit: %q", g.r.calls)
	}
}

// A socket whose text changed is restarted, so it binds as its new text says: the gateway stops, the socket restarts,
// the gateway starts again. An unchanged socket is not restarted.
func TestAChangedSocketIsRestarted(t *testing.T) {
	g := newGatewayWorld(t)
	if err := g.b.ConvergeGateway(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(g.b.P.Systemd, box.GatewaySocketUnit), []byte("[Socket]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	g.r.calls = nil
	if err := g.b.ConvergeGateway(); err != nil {
		t.Fatal(err)
	}
	stop := slices.Index(g.r.calls, "systemctl stop "+box.GatewayUnit)
	socket := slices.Index(g.r.calls, "systemctl restart "+box.GatewaySocketUnit)
	start := slices.Index(g.r.calls, "systemctl restart "+box.GatewayUnit)
	if stop < 0 || socket < stop || start < socket {
		t.Errorf("not the gateway stopped, the socket restarted, then the gateway: %q", g.r.calls)
	}

	g.r.calls = nil
	if err := g.b.ConvergeGateway(); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(g.r.calls, func(c string) bool { return !strings.HasPrefix(c, "systemctl is-active") }) {
		t.Errorf("an unchanged socket: %q", g.r.calls)
	}
}
