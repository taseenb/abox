package ext

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// The agents' harness listens on its own port only: the box's other ports (the web, the secrets proxy, the gateway, the
// person's server) are SocketBindDeny=, on IPv4 and IPv6.
func TestTheAgentsHarnessCannotListenOnTheBoxsOtherPorts(t *testing.T) {
	for _, c := range []struct {
		id   string
		want []string
	}{
		{"opencode", []string{"ipv4:tcp:49381-49384", "ipv6:tcp:49381-49384"}},
		{"claude-code", []string{"ipv4:tcp:49380-49384", "ipv6:tcp:49380-49384"}},
	} {
		data, err := os.ReadFile("../../../extensions/" + c.id + "/extension.json")
		if err != nil {
			t.Fatal(err)
		}
		m, err := Parse(data, c.id)
		if err != nil {
			t.Fatal(err)
		}
		m.Origin, m.Dir = OriginAbox, "/opt/abox/extensions/"+c.id
		units, err := m.RenderAll(RenderInput{Values: Values{Home: "/home/abox-agents", UID: "1001"}, Tree: "/opt/abox",
			Credstore: "/etc/credstore.encrypted", Sealed: func(string) bool { return true },
			Agents: AgentsAccount{User: "abox-agents", Group: "abox-agents", AdminHome: "/home/admin", HarnessPort: 49380,
				Limits: box.UnitLimits{ServerMemory: "6G", ServerCPU: "300%", ServerTasks: "1024"}}})
		if err != nil {
			t.Fatal(err)
		}
		u, ok := units["abox-"+c.id+".service"]
		if !ok {
			t.Fatalf("%s: no unit", c.id)
		}
		var got []string
		for _, line := range strings.Split(u, "\n") {
			if rule, ok := strings.CutPrefix(line, "SocketBindDeny="); ok {
				got = append(got, rule)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.id, got, c.want)
		}
	}
}

func TestBindDenyLeavesOnlyTheHarnesssOwnPort(t *testing.T) {
	for own, want := range map[int][]string{
		0:     {"ipv4:tcp:49380-49384", "ipv6:tcp:49380-49384"},
		49380: {"ipv4:tcp:49381-49384", "ipv6:tcp:49381-49384"},
		49382: {"ipv4:tcp:49380-49381", "ipv4:tcp:49383-49384", "ipv6:tcp:49380-49381", "ipv6:tcp:49383-49384"},
		49383: {"ipv4:tcp:49380-49382", "ipv4:tcp:49384", "ipv6:tcp:49380-49382", "ipv6:tcp:49384"},
		49384: {"ipv4:tcp:49380-49383", "ipv6:tcp:49380-49383"},
		50000: {"ipv4:tcp:49380-49384", "ipv6:tcp:49380-49384"},
	} {
		var got []string
		for _, line := range bindDeny(own) {
			got = append(got, strings.TrimPrefix(line, "SocketBindDeny="))
		}
		if !slices.Equal(got, want) {
			t.Errorf("own %d: %q, want %q", own, got, want)
		}
	}
	if box.DevHarnessPort != 49384 || box.GatewayPort != 49383 || box.SecretsProxyPort != 49382 {
		t.Errorf("the box's ports moved: the bind rules' range is %d-%d", boxPortsFirst, boxPortsLast)
	}
}
