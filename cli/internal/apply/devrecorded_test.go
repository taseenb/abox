package apply

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// A recorded person's account that differs from the default name is the one Dev and the gateway use.
func TestTheRecordedPersonIsDevsAndTheGateways(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"))
	home := filepath.Join(w.root, "srv", "pat")
	instance := `{"schema":"abox/instance@1","schema_version":1,"dev_account":{"name":"pat","uid":2001,"group":"staff",` +
		`"home":"` + home + `","marker":"` + box.DevMarker + `"}}` + "\n"
	if err := os.WriteFile(w.b.P.Instance, []byte(instance), 0o644); err != nil {
		t.Fatal(err)
	}
	want := box.DevAccount{User: "pat", Group: "staff", UID: "2001", Home: home}
	if got := w.b.gatewayDev(); got != want {
		t.Errorf("the gateway's: %+v", got)
	}
	if got := w.b.Dev(); got != want {
		t.Errorf("Dev: %+v", got)
	}
}
