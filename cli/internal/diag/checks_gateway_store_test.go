package diag

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// The person's other stored credential, before the gateway's line where git's store puts it, leaves the check ok.
func TestCheckGatewayWithThePersonsOtherCredentials(t *testing.T) {
	const sec = "0123456789abcdef0123456789abcdef"
	w := newDoctorWorld(t)
	gatewayBox(t, w, sec, sec, 0)
	path := filepath.Join(w.devHome(), box.GatewayCredentialsFile)
	data := append([]byte("https://someone:tok3n@github.example\n"), box.GatewayStoreLine("abox-dev", []byte(sec))...)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkGateway).Checks,
		ok("gateway", "active on 127.0.0.1:49383, its secret sealed and the same in the person's .git-credentials (0600)"))
}
