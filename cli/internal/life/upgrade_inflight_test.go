package life

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// An update is refused while agentd runs a run, up and down alike (the installed release refuses before a hand-over),
// a dry run too, and before anything changes; a waiting run, a stopped agentd or no run lets it through.
func TestAnUpdateIsRefusedWhileARunIsInFlight(t *testing.T) {
	const refusal = "A run is in flight. Wait for it, or run sudo abox stop TASK, then upgrade."
	building := `{"runs":[{"id":"r1","phase":"building"}]}`
	waiting := `{"runs":[{"id":"r1","phase":"waiting"}]}`
	for _, c := range []struct {
		version, status string
		agentd, dry     bool
		want            string
	}{
		{"0.44.1", building, true, false, refusal},
		{"0.44.0", building, true, false, refusal},
		{"0.44.1", building, true, true, refusal},
		{"0.44.0", building, true, true, refusal},
		{"0.44.1", building, false, false, ""},
		{"0.44.1", waiting, true, false, ""},
		{"0.44.0", waiting, true, false, ""},
		{"0.44.1", `{"runs":[]}`, true, false, ""},
		{"0.44.0", "", true, false, ""},
	} {
		name := c.version + " " + c.status
		b := newUpgradeBox(t)
		if c.agentd {
			b.run.On("systemctl", "is-active", "--quiet", "abox-agentd.service")
		}
		_, handed := upgradeRun(t, b, 0)
		if c.status != "" {
			dir := box.AgentdStateDir(b.p)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(c.status), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		src := releaseTree(t, filepath.Join(b.root, "src-"+c.version), c.version, 1)
		b.u.S.Getenv = env(map[string]string{"ABOX_TEST": "1"})
		err := b.runUpgrade(src, c.dry, handed)
		if c.want == "" {
			if err != nil || len(*handed) != 1 {
				t.Errorf("%s: %v, handed over %d times", name, err, len(*handed))
			}
			continue
		}
		if err == nil || err.Error() != c.want {
			t.Errorf("%s (dry %v): %v, want %q", name, c.dry, err, c.want)
		}
		if len(*handed) != 0 {
			t.Errorf("%s: handed over", name)
		}
		if slices.ContainsFunc(b.run.Calls(), func(call string) bool {
			return strings.HasPrefix(call, "systemctl") && !strings.HasPrefix(call, "systemctl is-active")
		}) {
			t.Errorf("%s: a unit changed: %q", name, b.run.Calls())
		}
		if _, err := os.Stat(b.u.SnapshotRoot()); err == nil {
			t.Errorf("%s: a snapshot was taken", name)
		}
	}
}
