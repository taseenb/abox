package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/configsync"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A conflict answered [s]kip (or Ctrl-D) cancels the sync: "nothing was synced", exit 1, no write or apply on the box, nothing
// written here (no record either); Ctrl-C at the question is exit 130; [l]ocal still syncs and applies.
func TestASkipCancelsTheSync(t *testing.T) {
	const local, box = `{"a": 1}`, `{"a": 2}`
	for _, c := range []struct {
		name    string
		answers []string
		fail    error
		code    int
	}{{"skip", []string{"s"}, nil, 1}, {"a typo, then skip", []string{"x", "skip"}, nil, 1}, {"Ctrl-D", nil, sys.ErrNoInput, 1},
		{"Ctrl-C", nil, sys.ErrInterrupted, 130}} {
		t.Run(c.name, func(t *testing.T) {
			h, reg, home := clientSync(t, box)
			mine := filepath.Join(home, ".abox", "config.json")
			writeFile(t, mine, local)
			h.Env.InTTY = true
			h.Prompt.Answers, h.Prompt.Fail = c.answers, c.fail
			code := h.Run(reg, "-b", "prod", "config", "sync")
			out, errOut := h.Out.String(), h.Err.String()
			if code != c.code || configWrites(h) != 0 || strings.Contains(out, "Applied") || strings.Contains(out, "in sync") {
				t.Fatalf("exit %d (writes %d) %q %q", code, configWrites(h), out, errOut)
			}
			if said := strings.Contains(out, "nothing was synced\n"); said != (c.code == 1) {
				t.Fatalf("the cancel's line: %q", out)
			}
			if got, _ := os.ReadFile(mine); string(got) != local {
				t.Fatalf("this machine's copy changed: %s", got)
			}
			if _, err := os.Stat(configsync.ClientStateFile(home, "prod")); !os.IsNotExist(err) {
				t.Fatalf("a record was written: %v", err)
			}
		})
	}
	h, reg, home := clientSync(t, box)
	writeFile(t, filepath.Join(home, ".abox", "config.json"), local)
	h.Env.InTTY = true
	h.Prompt.Answers = []string{"l", "y"}
	if code := h.Run(reg, "-b", "prod", "config", "sync"); code != 0 || configWrites(h) != 1 || !strings.Contains(h.Out.String(), "config: sent 1 file to prod") {
		t.Fatalf("local: exit %d (writes %d) %q %q", code, configWrites(h), h.Out.String(), h.Err.String())
	}
	if _, err := os.Stat(configsync.ClientStateFile(home, "prod")); err != nil {
		t.Fatalf("no record after a sync: %v", err)
	}
}

// --json names what moved and the backups: no kept list (a conflict is settled or the sync cancelled).
func TestConfigSyncJSONHasNoKept(t *testing.T) {
	h, reg, home := clientSync(t, `{"a": 2}`)
	writeFile(t, filepath.Join(home, ".abox", "config.json"), `{"a": 1}`)
	code := h.Run(reg, "-b", "prod", "config", "sync", "--json", "--prefer", "local", "--yes")
	if out := h.Out.String(); code != 0 || !strings.Contains(out, `"pushed"`) || strings.Contains(out, `"kept"`) {
		t.Fatalf("exit %d %q %q", code, out, h.Err.String())
	}
}
