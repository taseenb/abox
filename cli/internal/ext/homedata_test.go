package ext

import (
	"slices"
	"strings"
	"testing"
)

func TestAManifestsDataHooksRunAsOneAccount(t *testing.T) {
	const both = "the data folders are all in the agents' home (~/…) or all outside it"
	for _, c := range []struct {
		dirs    []any
		hooks   bool
		refused bool
	}{
		{[]any{"/var/lib/ext-test", "~/.local/share/ext-test"}, true, true},
		{[]any{"/var/lib/ext-test", "~/.local/share/ext-test"}, false, false},
		{[]any{"~/.local/share/ext-test"}, true, false},
		{[]any{"/var/lib/ext-test"}, true, false},
	} {
		_, problems := loadEdited(t, func(m map[string]any) {
			data := map[string]any{"dirs": c.dirs}
			if c.hooks {
				data["backup"], data["restore"] = "hooks/backup", "hooks/restore"
			}
			m["data"] = data
			delete(m["credentials"].(map[string]any)["ext_test_db"].(map[string]any), "unless_data")
		})
		if got := strings.Contains(strings.Join(problems, "\n"), both); got != c.refused || !c.refused && len(problems) > 0 {
			t.Errorf("%v, hooks %v: %q", c.dirs, c.hooks, problems)
		}
	}
}

// The sandbox of a data hook with folders in the agents' home: their account (a harness's hook in its own group), the
// homes empty but for the folders, wherever the home is.
func TestTheSandboxOfDataInTheAgentsHome(t *testing.T) {
	m, s := helloSandbox(t, "")
	s.DataDirs, s.Account = nil, m.AgentsHook("abox-agent", "abox-agent")
	s.Dump = "/var/backups/abox/hello/.staging-x/ext/hello"
	s.Host.Homes = []string{"/home/abox", "/home/abox-agent", "/home/admin"}
	s.HomeDirs = []string{"/home/abox-agent/.local/share/hello"}
	sandboxGolden(t, "hook-agents-home.txt", strings.Join(SandboxProfile(m, s), "\n")+"\n")

	s.Host.Homes = []string{"/srv/abox", "/srv/abox-agent"}
	s.HomeDirs = []string{"/srv/abox-agent/.local/share/hello"}
	props := SandboxProfile(m, s)
	if hidden := prop(props, "InaccessiblePaths"); prop(props, "ProtectHome") != "yes" || strings.Contains(hidden, "/srv/abox-agent") || !strings.Contains(hidden, "-/srv/abox") ||
		!strings.Contains(prop(props, "TemporaryFileSystem"), " /srv/abox-agent:ro") {
		t.Errorf("a home elsewhere: %q", props)
	}

	if a := (&Manifest{ID: "opencode"}).AgentsHook("u", "g"); a.Group != "g" {
		t.Errorf("not a harness: %+v", a)
	}
	harness := &Manifest{ID: "opencode", Origin: OriginAbox, Provides: map[string]Provide{HarnessContract: {Service: "s"}}}
	if a := harness.AgentsHook("u", "g"); a.User != "u" || a.Group != "abox-harness-opencode" || !slices.Equal(a.Groups, []string{"g"}) {
		t.Errorf("a harness: %+v", a)
	}
}
