package box

import (
	"testing"
	"time"
)

func TestUnitLimitsOf(t *testing.T) {
	at := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
	small := ComputeCapacity(Machine{Cores: 2, MemTotalBytes: 4 * gib, DiskFreeBytes: 50 * gib}, 0, at)
	mini := ComputeCapacity(Machine{Cores: 16, MemTotalBytes: 32 * gib, DiskFreeBytes: 115 * gib, ExtMemGiB: 2}, 0, at)
	large := ComputeCapacity(Machine{Cores: 64, MemTotalBytes: 256 * gib, DiskFreeBytes: 2000 * gib}, 0, at)
	set := ComputeCapacity(Machine{Cores: 16, MemTotalBytes: 32 * gib, DiskFreeBytes: 115 * gib, ExtMemGiB: 2}, 3, at)
	for _, tc := range []struct {
		name string
		c    *Capacity
		want UnitLimits
	}{
		{"none", nil, UnitLimits{"8G", "400%", "512", "8", "4G", "200%", "256"}},
		// one slot; the server keeps half the memory when the reserve would leave it nothing, and one core
		{"small", &small, UnitLimits{"2048M", "100%", "512", "6", "2048M", "100%", "256"}},
		{"mini", &mini, UnitLimits{"26624M", "1500%", "3584", "18", "16384M", "800%", "1024"}},
		{"large", &large, UnitLimits{"258048M", "6300%", "8192", "36", "131072M", "3200%", "2176"}},
		{"set to 3", &set, UnitLimits{"26624M", "1500%", "1536", "10", "16384M", "800%", "512"}},
		{"no figures", &Capacity{Slots: 2}, UnitLimits{"8G", "400%", "1024", "8", "4G", "200%", "384"}},
	} {
		if got := UnitLimitsOf(tc.c); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
	if small.Slots != 1 || mini.Slots != 7 || large.Slots != MaxSlots || set.Slots != 3 {
		t.Errorf("slots: %d %d %d %d", small.Slots, mini.Slots, large.Slots, set.Slots)
	}
}

// A template rendered with no limits given has the fixed ones.
func TestRenderUnitFillsTheLimits(t *testing.T) {
	tmpl := "MemoryMax=__ABOX_LIMIT_SERVER_MEMORY__\nCPUQuota=__ABOX_LIMIT_SERVER_CPU__\nTasksMax=__ABOX_LIMIT_SERVER_TASKS__\n" +
		"MaxConnections=__ABOX_LIMIT_HELPER_CONNECTIONS__\nMemoryMax=__ABOX_LIMIT_HELPER_MEMORY__\nCPUQuota=__ABOX_LIMIT_HELPER_CPU__\n" +
		"TasksMax=__ABOX_LIMIT_AGENTD_TASKS__\n"
	want := "MemoryMax=8G\nCPUQuota=400%\nTasksMax=512\nMaxConnections=8\nMemoryMax=4G\nCPUQuota=200%\nTasksMax=256\n"
	if got := RenderUnit(tmpl, UnitValues{}); got != want {
		t.Errorf("rendered:\n%s", got)
	}
	got := RenderUnit(tmpl, UnitValues{Limits: UnitLimits{ServerTasks: "3584"}})
	if want := "MemoryMax=8G\nCPUQuota=400%\nTasksMax=3584\n"; got[:len(want)] != want {
		t.Errorf("one limit given:\n%s", got)
	}
}
