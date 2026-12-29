package ext

import (
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// The agents' provider retries forever every 5 s, waits for the network, stops within 30 s, and sees the skills store
// read-only at ~/.agents/skills.
func TestTheAgentsProviderLifecycleAndSkillsBind(t *testing.T) {
	data, err := os.ReadFile("../../../extensions/opencode/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Parse(data, "opencode")
	if err != nil {
		t.Fatal(err)
	}
	m.Dir = "/opt/abox/extensions/opencode"
	limits := box.UnitLimits{ServerMemory: "6G", ServerCPU: "300%", ServerTasks: "1024"}
	units, err := m.RenderAll(RenderInput{Values: Values{Home: "/home/abox-agent", UID: "1001"}, Tree: "/opt/abox",
		Credstore: "/etc/credstore.encrypted", Sealed: func(string) bool { return true },
		Agents: AgentsAccount{User: "abox-agent", Group: "abox-agent", AdminHome: "/home/admin", Limits: limits,
			Skills: "/var/lib/abox/skills/store"}})
	if err != nil {
		t.Fatal(err)
	}
	u := units["abox-opencode.service"]
	for _, want := range []string{"\nStartLimitIntervalSec=0\n", "\nRestartSec=5\n", "\nTimeoutStopSec=30\n",
		"\nAfter=network-online.target\n", "\nWants=network-online.target\n",
		"\nBindReadOnlyPaths=-/var/lib/abox/skills/store:/home/abox-agent/.agents/skills\n"} {
		if !strings.Contains(u, want) {
			t.Errorf("the provider has no %q:\n%s", strings.TrimSpace(want), u)
		}
	}
	if strings.Contains(u, "StartLimitBurst=") {
		t.Errorf("the provider has a start limit:\n%s", u)
	}
}
