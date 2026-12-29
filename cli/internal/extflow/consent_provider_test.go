package extflow

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// The consent lists an agents' provider among the system units, run as the agents.
func TestTheConsentListsAnAgentsProvider(t *testing.T) {
	m := &ext.Manifest{ID: "serves", Version: "1.0.0", Name: "Serves", Services: map[string]ext.Service{
		"harness": {As: ext.AsAgents, Run: []string{"/usr/bin/harness"}}},
		Provides: map[string]ext.Provide{"agent-harness@1": {Service: "harness"}}}
	c := ConsentOf(m, map[string][]byte{}, ConsentSource{Kind: "dir", Location: "serves"}, "", nil, nil)
	if len(c.AsRoot.Units) != 1 || c.AsRoot.Units[0] != (ConsentUnit{Name: "abox-serves-harness.service", User: "agents"}) {
		t.Errorf("units %+v", c.AsRoot.Units)
	}
	if len(c.Agents.Units) != 0 {
		t.Errorf("agents' units %v", c.Agents.Units)
	}
}

// A harness's consent says the agents' account, their writable home, network and provider keys; never "sandboxed".
func TestTheConsentSaysWhatAHarnessGets(t *testing.T) {
	m := &ext.Manifest{ID: "claude-code", Version: "1.0.0", Name: "Claude", Services: map[string]ext.Service{
		"harness": {As: ext.AsAgents, Run: []string{"/usr/bin/harness"}}},
		Provides: map[string]ext.Provide{"agent-harness@1": {Service: "harness"}}}
	c := ConsentOf(m, map[string][]byte{}, ConsentSource{Kind: "dir", Location: "claude-code"}, "", nil, nil)
	var b strings.Builder
	DrawConsent(&b, c)
	out := b.String()
	if !strings.Contains(out, "abox-claude-code-harness.service (runs as the agents' account, with their home writable and the network, and loads the active harness's provider keys)") {
		t.Errorf("the consent:\n%s", out)
	}
	if strings.Contains(out, "as its own account") {
		t.Errorf("the consent calls the harness its own account:\n%s", out)
	}
}
