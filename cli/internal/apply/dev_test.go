package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// Every system unit that runs as the agents, and agentd and the web, hide the person's home ("-": a box without
// the account still starts).
func TestTheAgentsUnitsHideThePersonsHome(t *testing.T) {
	const hidden = "InaccessiblePaths=-/home/abox-dev"
	v := box.UnitValuesOf(box.Paths{User: "abox", Group: "abox", Home: "/home/abox", Tree: "/opt/abox"})
	if v.Dev.Home != "/home/abox-dev" {
		t.Fatalf("the person's home: %q", v.Dev.Home)
	}
	for _, name := range []string{"abox-workspace@.service", "abox-agentd.service", "abox-web.service"} {
		data, err := os.ReadFile(filepath.Join(repo(t), "systemd", name))
		if err != nil {
			t.Fatal(err)
		}
		if text := box.RenderUnit(string(data), v); !strings.Contains(text, "\n"+hidden+"\n") || strings.Contains(text, "__ABOX_DEV_HOME__") {
			t.Errorf("%s does not hide the person's home:\n%s", name, text)
		}
	}
	for _, c := range pinHarnesses {
		data, err := os.ReadFile(filepath.Join(repo(t), filepath.FromSlash(c.h.Manifest)))
		if err != nil {
			t.Fatal(err)
		}
		m, err := ext.Parse(data, c.h.ID)
		if err != nil {
			t.Fatal(err)
		}
		m.Origin, m.Dir = ext.OriginAbox, "/opt/abox/extensions/"+c.h.ID
		units, err := m.RenderAll(ext.RenderInput{Values: ext.Values{Home: "/home/abox-agent", UID: "1002"}, Tree: "/opt/abox",
			Credstore: "/etc/credstore.encrypted", Agents: ext.AgentsAccount{User: "abox-agent", Group: "abox-agent",
				AdminHome: "/home/abox", DevHome: v.Dev.Home, Limits: box.UnitLimits{ServerMemory: "6G", ServerCPU: "300%", ServerTasks: "1024"}},
			Sealed: func(string) bool { return true }, HarnessKeys: []string{"provider_deepseek"}})
		if err != nil {
			t.Fatalf("%s: %v", c.h.ID, err)
		}
		if !strings.Contains(units[c.unit], "\n"+hidden+"\n") {
			t.Errorf("%s's %s does not hide the person's home:\n%s", c.h.ID, c.unit, units[c.unit])
		}
	}
}
