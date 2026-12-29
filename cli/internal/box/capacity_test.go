package box

import (
	"strings"
	"testing"
	"time"
)

// Each term is what is left after the reserve over a run's need; the smallest limits the slots (1-16).
func TestComputeCapacity(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name      string
		m         Machine
		override  int
		terms     CapacityTerms
		computed  int
		limitedBy string
		slots     int
	}{
		{"a mini PC", Machine{Cores: 16, MemTotalBytes: 312 * gib / 10, DiskFreeBytes: 115 * gib, ExtMemGiB: 2},
			0, CapacityTerms{CPU: 7, RAM: 8, Disk: 11}, 7, "cpu", 7},
		{"2 cores and 4 GiB", Machine{Cores: 2, MemTotalBytes: 4 * gib, DiskFreeBytes: 50 * gib},
			0, CapacityTerms{CPU: 0, RAM: 0, Disk: 5}, 1, "cpu", 1},
		{"less memory than the reserve", Machine{Cores: 8, MemTotalBytes: 3 * gib, DiskFreeBytes: 50 * gib},
			0, CapacityTerms{CPU: 3, RAM: 0, Disk: 5}, 1, "ram", 1},
		{"64 cores and 256 GiB", Machine{Cores: 64, MemTotalBytes: 256 * gib, DiskFreeBytes: 1000 * gib},
			0, CapacityTerms{CPU: 31, RAM: 84, Disk: 100}, 16, "cpu", 16},
		{"borderline without Memory", Machine{Cores: 32, MemTotalBytes: 25 * gib, DiskFreeBytes: 200 * gib},
			0, CapacityTerms{CPU: 15, RAM: 7, Disk: 20}, 7, "ram", 7},
		{"borderline with Memory", Machine{Cores: 32, MemTotalBytes: 25 * gib, DiskFreeBytes: 200 * gib, ExtMemGiB: 2},
			0, CapacityTerms{CPU: 15, RAM: 6, Disk: 20}, 6, "ram", 6},
		{"a small disk", Machine{Cores: 16, MemTotalBytes: 64 * gib, DiskFreeBytes: 25 * gib},
			0, CapacityTerms{CPU: 7, RAM: 20, Disk: 2}, 2, "disk", 2},
		{"an override", Machine{Cores: 16, MemTotalBytes: 312 * gib / 10, DiskFreeBytes: 115 * gib, ExtMemGiB: 2},
			3, CapacityTerms{CPU: 7, RAM: 8, Disk: 11}, 7, "cpu", 3},
		{"an override above the computed value", Machine{Cores: 2, MemTotalBytes: 4 * gib, DiskFreeBytes: 50 * gib},
			4, CapacityTerms{CPU: 0, RAM: 0, Disk: 5}, 1, "cpu", 4},
	} {
		got := ComputeCapacity(c.m, c.override, now)
		if got.Terms != c.terms || got.Computed != c.computed || got.LimitedBy != c.limitedBy || got.Slots != c.slots ||
			got.Override != c.override || got.Machine != c.m || got.MeasuredAt != "2026-11-16T12:00:00Z" {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	if p := ComputeCapacity(Machine{Cores: 4, ExtMemGiB: 2}, 0, now).Profile; p["reserve_mem_gib"] != 6 || p["run_cores"] != 2 {
		t.Errorf("the profile with Memory: %v", p)
	}
}

func TestCapacitySummary(t *testing.T) {
	m := Machine{Cores: 16, MemTotalBytes: 32 * gib, DiskFreeBytes: 115 * gib}
	if got := ComputeCapacity(m, 0, time.Time{}).Summary(); got != "7 (limited by cpu)" {
		t.Errorf("auto: %q", got)
	}
	got := ComputeCapacity(m, 3, time.Time{}).Summary()
	if !strings.HasPrefix(got, "3 (set by limits.max_parallel_runs") || !strings.Contains(got, "the box's cpu allows 7") {
		t.Errorf("an override: %q", got)
	}
}

func TestCapacitySame(t *testing.T) {
	m := Machine{Cores: 16, MemTotalBytes: 32 * gib, DiskFreeBytes: 115 * gib}
	a := ComputeCapacity(m, 0, time.Unix(0, 0))
	m2 := m
	m2.DiskFreeBytes += 3 * gib
	if b := ComputeCapacity(m2, 0, time.Unix(100, 0)); !a.Same(b) {
		t.Error("a later measure with a little more disk is not the same")
	}
	m3 := m
	m3.DiskFreeBytes -= 6 * gib
	if b := ComputeCapacity(m3, 0, time.Unix(100, 0)); b.Terms.Disk == a.Terms.Disk || !a.Same(b) {
		t.Errorf("a disk term that limits nothing is not the same: %+v vs %+v", a.Terms, b.Terms)
	}
	small := Machine{Cores: 16, MemTotalBytes: 64 * gib, DiskFreeBytes: 25 * gib}
	smaller := small
	smaller.DiskFreeBytes = 15 * gib
	if ComputeCapacity(small, 0, time.Unix(0, 0)).Same(ComputeCapacity(smaller, 0, time.Unix(0, 0))) {
		t.Error("a limiting disk's step is the same")
	}
	if b := ComputeCapacity(m, 3, time.Unix(0, 0)); a.Same(b) {
		t.Error("an override is the same")
	}
	m2.Cores = 8
	if b := ComputeCapacity(m2, 0, time.Unix(0, 0)); a.Same(b) {
		t.Error("other hardware is the same")
	}
}

// Cores exactly, memory within 2 %: a boot's few MiB are the same hardware, a real change is not.
func TestSameHardware(t *testing.T) {
	m := Machine{Cores: 16, MemTotalBytes: 32 * gib}
	for _, c := range []struct {
		name string
		o    Machine
		want bool
	}{
		{"equal", m, true},
		{"4 MiB less after a boot", Machine{Cores: 16, MemTotalBytes: 32*gib - 4<<20}, true},
		{"2 % more", Machine{Cores: 16, MemTotalBytes: 32*gib + 32*gib/50}, true},
		{"2 GiB more", Machine{Cores: 16, MemTotalBytes: 34 * gib}, false},
		{"other cores", Machine{Cores: 8, MemTotalBytes: 32 * gib}, false},
	} {
		if got := m.SameHardware(c.o); got != c.want || c.o.SameHardware(m) != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestReadCapacity(t *testing.T) {
	if c, err := ReadCapacity([]byte(`{"slots": 7, "limited_by": "cpu", "computed": 7}`)); err != nil || c.Slots != 7 {
		t.Errorf("a valid file: %+v %v", c, err)
	}
	for _, bad := range []string{`not json`, `{"slots": 0}`, `{"slots": 17}`, `{}`} {
		if _, err := ReadCapacity([]byte(bad)); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}

func TestParseMemTotal(t *testing.T) {
	if n, ok := ParseMemTotal("MemFree:  100 kB\nMemTotal:       32718340 kB\n"); !ok || n != 32718340*1024 {
		t.Errorf("got %d %v", n, ok)
	}
	for _, bad := range []string{"", "MemFree: 1 kB\n", "MemTotal: x kB\n", "MemTotal: 0 kB\n"} {
		if _, ok := ParseMemTotal(bad); ok {
			t.Errorf("%q: accepted", bad)
		}
	}
}

func TestParallelRunsOverrideValues(t *testing.T) {
	for _, c := range []struct {
		value any
		n     int
		ok    bool
	}{
		{nil, 0, true}, {"auto", 0, true}, {float64(1), 1, true}, {float64(16), 16, true},
		{float64(0), 0, false}, {float64(17), 0, false}, {1.5, 0, false}, {"2", 0, false}, {"AUTO", 0, false},
	} {
		if n, ok := parallelRunsOverride(c.value); n != c.n || ok != c.ok {
			t.Errorf("%v: %d %v", c.value, n, ok)
		}
	}
}
