package ext

import (
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// A ServesPort harness gets the box's port as ABOX_HARNESS_PORT: another installed port binds that one. A harness
// serving none, and port 0, set nothing.
func TestTheHarnessUnitHasTheBoxsPort(t *testing.T) {
	render := func(path, id string, port int) string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		m, err := Parse(data, id)
		if err != nil {
			t.Fatal(err)
		}
		m.Origin, m.Dir = OriginAbox, "/opt/abox/extensions/"+id
		units, err := m.RenderAll(RenderInput{Values: Values{Home: "/home/abox-agent", UID: "1002"}, Tree: "/opt/abox",
			Credstore: "/etc/credstore.encrypted", Agents: AgentsAccount{User: "abox-agent", Group: "abox-agent", AdminHome: "/home/abox", HarnessPort: port,
				Limits: box.UnitLimits{ServerMemory: "6G", ServerCPU: "300%", ServerTasks: "1024"}},
			Sealed: func(string) bool { return true }})
		if err != nil {
			t.Fatal(err)
		}
		var all strings.Builder
		for _, u := range units {
			all.WriteString(u)
		}
		return all.String()
	}
	if got := render("../../../extensions/opencode/extension.json", "opencode", 50001); !strings.Contains(got, `Environment="ABOX_HARNESS_PORT=50001"`) {
		t.Errorf("no port in the unit:\n%s", got)
	}
	if got := render("../../../extensions/opencode/extension.json", "opencode", 0); strings.Contains(got, "ABOX_HARNESS_PORT") {
		t.Errorf("a port of 0 set one:\n%s", got)
	}
	if got := render("../../../extensions/claude-code/extension.json", "claude-code", 50001); strings.Contains(got, "ABOX_HARNESS_PORT") {
		t.Errorf("a harness that serves no port got one:\n%s", got)
	}
}
