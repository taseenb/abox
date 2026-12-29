package ext

import (
	"strconv"

	"github.com/taseenb/abox/cli/internal/box"
)

// An extension's system service is bounded, so a leak takes its own memory and tasks, never the memory agentd and the
// harness run in, and under load it yields to the core (box.ExtSliceUnit). The agents' provider keeps the box's server
// limits (AgentsAccount.sandbox), and an agents' user service runs in the agents' user manager, under neither.

// ServiceMemoryMax: a system service's MemoryMax=: resources.mem_gib plus a quarter, in MiB (2 GiB: 2560M), or
// CallMemoryMax (a harness export's bound) when none is declared. mem_gib is the extension's, and each of its services
// gets the whole bound, not a share: the manifest names no service's part, and an even share would hold a database
// below its declared need as soon as a sidecar runs beside it. The bound is a leak's ceiling; the capacity sum counts
// mem_gib once.
func (m *Manifest) ServiceMemoryMax() string {
	if gib := m.MemGiB(); gib > 0 {
		return strconv.Itoa(gib*1024*5/4) + "M"
	}
	return CallMemoryMax
}

// serviceBounds: a system service's slice and bounds. A Compose service's unit runs the Compose CLI: the bound reaches
// it, not the containers it starts (their own limits are the Compose file's).
func (m *Manifest) serviceBounds() []string {
	return []string{"Slice=" + box.ExtSliceUnit, "MemoryMax=" + m.ServiceMemoryMax(), "TasksMax=" + CallTasksMax}
}
