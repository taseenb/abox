package ext

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// unitLines: the lines of text that start with key=.
func unitLines(text, key string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, key+"=") {
			out = append(out, line)
		}
	}
	return out
}

func wantBounds(t *testing.T, unit, text, memory string) {
	t.Helper()
	for key, want := range map[string]string{"Slice": "Slice=" + box.ExtSliceUnit, "MemoryMax": "MemoryMax=" + memory,
		"TasksMax": "TasksMax=" + CallTasksMax} {
		if got := unitLines(text, key); len(got) != 1 || got[0] != want {
			t.Errorf("%s: %s lines %q, want [%s]", unit, key, got, want)
		}
	}
}

// Every system unit of an extension's service is bounded: resources.mem_gib plus a quarter (in MiB), or the harness
// export's 2G when none is declared, and TasksMax= and Slice= the same for all. The extension's mem_gib bounds each of
// its services whole (svc-case's two system services both get 2560M), not a share. The agents' user service runs in
// the agents' user manager: no bound, no slice.
func TestAnExtensionsServicesAreBounded(t *testing.T) {
	declared := strings.Replace(renderCase, `"data":`, `"resources": {"mem_gib": 2}, "data":`, 1)
	for _, c := range []struct {
		data, memory string
	}{{renderCase, "2G"}, {declared, "2560M"}} {
		m, in := renderManifest(t, c.data)
		if got := m.ServiceMemoryMax(); got != c.memory {
			t.Errorf("ServiceMemoryMax %q, want %q", got, c.memory)
		}
		system, err := m.RenderAll(in)
		if err != nil {
			t.Fatal(err)
		}
		for _, unit := range []string{"abox-svc-case.service", "abox-svc-case-sweep.service"} {
			wantBounds(t, unit, system[unit], c.memory)
		}
		agents, err := m.RenderAgents(in)
		if err != nil {
			t.Fatal(err)
		}
		for unit, text := range agents {
			for _, key := range []string{"Slice", "MemoryMax", "TasksMax"} {
				if got := unitLines(text, key); got != nil {
					t.Errorf("the agents' user service %s has %q", unit, got)
				}
			}
		}
	}
	if CallTasksMax != "512" || CallMemoryMax != "2G" {
		t.Errorf("CallTasksMax %s, CallMemoryMax %s: the plan's bounds are 512 and 2G", CallTasksMax, CallMemoryMax)
	}
}

// Hindsight (mem_gib 2, its Compose project) bounds its Compose units like any other: the bound is the Compose CLI's,
// the containers' own limits are the Compose file's. The harness's provider keeps the box's server limits alone: one
// MemoryMax= and TasksMax=, and no extensions' slice.
func TestTheFirstPartyUnitsAreBoundedOnce(t *testing.T) {
	_, units := renderFirstParty(t, "hindsight")
	n := 0
	for unit, text := range units {
		if strings.HasSuffix(unit, ".service") {
			wantBounds(t, unit, text, "2560M")
			n++
		}
	}
	if n == 0 {
		t.Fatal("hindsight renders no service")
	}
	_, units = renderFirstParty(t, "opencode")
	text := units["abox-opencode.service"]
	if got := unitLines(text, "MemoryMax"); len(got) != 1 || got[0] != "MemoryMax=6G" {
		t.Errorf("the harness's MemoryMax= %q, want [MemoryMax=6G]", got)
	}
	if got := unitLines(text, "TasksMax"); len(got) != 1 || got[0] != "TasksMax=1024" {
		t.Errorf("the harness's TasksMax= %q, want [TasksMax=1024]", got)
	}
	if got := unitLines(text, "Slice"); got != nil {
		t.Errorf("the harness's unit is in %q", got)
	}
}
