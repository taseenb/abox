package extflow

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// A data hook of folders in the agents' home is no root code: the consent names it under the agents.
func TestTheConsentNamesTheAccountOfTheDataHooks(t *testing.T) {
	for dir, agents := range map[string]bool{"~/.local/share/hello": true, "/var/lib/hello": false} {
		m := &ext.Manifest{ID: "hello", Version: "1.0.0", Data: &ext.Data{Dirs: []string{dir}, Backup: "hooks/backup", Restore: "hooks/restore"}}
		c := ConsentOf(m, map[string][]byte{}, ConsentSource{Kind: "dir", Location: "hello"}, "", nil, nil)
		both, root := []string{"backup", "restore"}, "This is root code"
		var out bytes.Buffer
		DrawConsent(&out, c)
		if slices.Equal(c.Agents.Hooks, both) != agents || slices.Equal(c.AsRoot.Hooks, both) == agents ||
			strings.Contains(out.String(), "hooks as the agents: backup, restore") != agents || strings.Contains(out.String(), root) == agents {
			t.Errorf("%s: as root %q, as the agents %q\n%s", dir, c.AsRoot.Hooks, c.Agents.Hooks, out.String())
		}
	}
}
