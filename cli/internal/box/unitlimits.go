package box

import "fmt"

// UnitLimits are the agents' units' resource limits: a safety net against a runaway, not a throttle.
type UnitLimits struct {
	ServerMemory, ServerCPU, ServerTasks string
	HelperConnections                    string
	HelperMemory, HelperCPU              string
	AgentdTasks                          string
}

// fixedLimits are the limits of a box without a measurable capacity.
var fixedLimits = UnitLimits{
	ServerMemory: "8G", ServerCPU: "400%", ServerTasks: "512",
	HelperConnections: "8",
	HelperMemory:      "4G", HelperCPU: "200%",
	AgentdTasks: "256",
}

func (l UnitLimits) orFixed() UnitLimits {
	for _, f := range []struct {
		got   *string
		fixed string
	}{
		{&l.ServerMemory, fixedLimits.ServerMemory}, {&l.ServerCPU, fixedLimits.ServerCPU}, {&l.ServerTasks, fixedLimits.ServerTasks},
		{&l.HelperConnections, fixedLimits.HelperConnections},
		{&l.HelperMemory, fixedLimits.HelperMemory}, {&l.HelperCPU, fixedLimits.HelperCPU},
		{&l.AgentdTasks, fixedLimits.AgentdTasks},
	} {
		if *f.got == "" {
			*f.got = f.fixed
		}
	}
	return l
}

// UnitLimitsOf sizes the limits from capacity (nil, or no machine figures: the fixed memory and CPU limits).
func UnitLimitsOf(c *Capacity) UnitLimits {
	if c == nil {
		return fixedLimits
	}
	slots := max(c.Slots, 1)
	l := UnitLimits{
		ServerTasks:       fmt.Sprint(512 * slots),
		HelperConnections: fmt.Sprint(2*slots + 4),
		AgentdTasks:       fmt.Sprint(128*slots + 128),
	}
	if total := c.Machine.MemTotalBytes; total > 0 {
		reserve := uint64(max(c.Profile["reserve_mem_gib"], 0)) * gib
		server := total / 2
		if total > reserve && total-reserve > server {
			server = total - reserve
		}
		l.ServerMemory = mib(server)
		l.HelperMemory = mib(total / 2)
	}
	if cores := c.Machine.Cores; cores > 0 {
		l.ServerCPU = fmt.Sprintf("%d%%", max(cores-1, 1)*100)
		l.HelperCPU = fmt.Sprintf("%d%%", max(cores/2, 1)*100)
	}
	return l.orFixed()
}

func mib(bytes uint64) string { return fmt.Sprintf("%dM", bytes>>20) }
