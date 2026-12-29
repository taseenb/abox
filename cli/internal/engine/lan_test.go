package engine

import (
	"path/filepath"
	"strings"
	"testing"
)

// A box that resolves names through its router keeps that one address open to a networked service. A changed
// /etc/resolv.conf changes the unit at the next apply, and an apply with no change writes nothing: the record's inputs
// and the render read the same file.
func TestTheBoxsNameServerStaysOpenToANetworkedService(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.sandboxed(&code)
	files := helloTree()
	files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"run": [`, `"network": true, "run": [`, 1))
	w.addOutside("hello", files)
	config := `{"extensions": {"hello": {"port": 9090}}}`
	conf := filepath.Join(w.root, "etc", "resolv.conf")
	allowed := func() string {
		t.Helper()
		w.mustApply(w.desired(config))
		for _, u := range []string{"abox-hello.service", "abox-hello-tick.service"} {
			if allow := prop(strings.Split(w.read(filepath.Join(w.p.Systemd, u)), "\n"), "IPAddressAllow"); allow != "<none>" {
				return allow
			}
		}
		t.Fatal("no networked unit")
		return ""
	}
	writeTestFile(t, conf, "nameserver 192.168.1.1\n", 0o644)
	if got := allowed(); got != "192.168.1.1" {
		t.Errorf("allowed %q", got)
	}
	writeTestFile(t, conf, "nameserver 10.0.0.1\nnameserver 192.168.1.1\n", 0o644)
	if got := allowed(); got != "10.0.0.1 192.168.1.1" {
		t.Errorf("after a change: allowed %q", got)
	}
	writeTestFile(t, conf, "nameserver 192.168.1.1\nnameserver 10.0.0.1\n", 0o644)
	before := len(w.run.Calls())
	allowed()
	if after := w.run.Calls()[before:]; len(after) != 0 {
		t.Errorf("an apply with the same name servers ran %q", after)
	}
	drift := func() []string {
		return w.e.inputsDrift("hello", w.state()["hello"], map[string]any{"port": 9090.0, "flag": "x"})
	}
	if got := drift(); len(got) != 0 {
		t.Errorf("drift: %q", got)
	}
	writeTestFile(t, conf, "nameserver 10.0.0.1\n", 0o644)
	if got := drift(); len(got) == 0 {
		t.Error("a removed name server is no drift")
	}
}
