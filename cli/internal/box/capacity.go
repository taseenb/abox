package box

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// How many runs a box carries at once (CapacityFile, read by agentd), after the Reserve values and extensions' memory.
const (
	RunCores      = 2
	RunMemGiB     = 3
	RunDiskGiB    = 10
	ReserveCores  = 2
	ReserveMemGiB = 4
	MaxSlots      = 16
)

const gib = 1 << 30

func CapacityFile(p Paths) string { return filepath.Join(p.Etc, "capacity.json") }

func ParseMemTotal(meminfo string) (uint64, bool) { return memField(meminfo, "MemTotal:") }

func ParseMemAvailable(meminfo string) (uint64, bool) { return memField(meminfo, "MemAvailable:") }

func memField(meminfo, name string) (uint64, bool) {
	for _, line := range strings.Split(meminfo, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == name {
			kb, err := strconv.ParseUint(fields[1], 10, 64)
			return kb * 1024, err == nil && kb > 0
		}
	}
	return 0, false
}

func GiBText(bytes uint64) string { return fmt.Sprintf("%.1f GiB", float64(bytes)/gib) }

type Machine struct {
	Cores         int    `json:"cores"`
	MemTotalBytes uint64 `json:"mem_total_bytes"`
	DiskFreeBytes uint64 `json:"disk_free_bytes"`
	// ExtMemGiB: the memory the box's configured extensions take (GiB), kept from the runs.
	ExtMemGiB int `json:"ext_mem_gib"`
}

// SameHardware: the same cores and, within 2 %, the same memory (MemTotal moves a little between boots).
func (m Machine) SameHardware(o Machine) bool {
	if m.Cores != o.Cores {
		return false
	}
	lo, hi := min(m.MemTotalBytes, o.MemTotalBytes), max(m.MemTotalBytes, o.MemTotalBytes)
	return (hi-lo)*50 <= hi
}

type CapacityTerms struct {
	CPU  int `json:"cpu"`
	RAM  int `json:"ram"`
	Disk int `json:"disk"`
}

type Capacity struct {
	Machine    Machine        `json:"machine"`
	Profile    map[string]int `json:"profile"`
	Terms      CapacityTerms  `json:"terms"`
	Computed   int            `json:"computed"`
	LimitedBy  string         `json:"limited_by"`
	Override   int            `json:"override"`
	Slots      int            `json:"slots"`
	MeasuredAt string         `json:"measured_at"`
}

// ComputeCapacity: slots are the smallest term (left after the reserve / a run's need), clamped to 1-MaxSlots; a
// nonzero override is what agentd uses, the computed value beside it.
func ComputeCapacity(m Machine, override int, now time.Time) Capacity {
	reserveMem := ReserveMemGiB + max(m.ExtMemGiB, 0)
	terms := CapacityTerms{
		CPU:  max(0, (m.Cores-ReserveCores)/RunCores),
		RAM:  max(0, int((float64(m.MemTotalBytes)/gib-float64(reserveMem))/RunMemGiB)),
		Disk: max(0, int(float64(m.DiskFreeBytes)/gib/RunDiskGiB)),
	}
	if float64(m.MemTotalBytes)/gib < float64(reserveMem) {
		terms.RAM = 0
	}
	computed, limitedBy := terms.CPU, "cpu"
	if terms.RAM < computed {
		computed, limitedBy = terms.RAM, "ram"
	}
	if terms.Disk < computed {
		computed, limitedBy = terms.Disk, "disk"
	}
	computed = min(max(computed, 1), MaxSlots)
	slots := computed
	if override > 0 {
		slots = override
	}
	return Capacity{
		Machine: m,
		Profile: map[string]int{
			"run_cores": RunCores, "run_mem_gib": RunMemGiB, "run_disk_gib": RunDiskGiB,
			"reserve_cores": ReserveCores, "reserve_mem_gib": reserveMem,
		},
		Terms:      terms,
		Computed:   computed,
		LimitedBy:  limitedBy,
		Override:   override,
		Slots:      slots,
		MeasuredAt: now.UTC().Format(time.RFC3339),
	}
}

func (c Capacity) Summary() string {
	return fmt.Sprintf("%d (%s)", c.Slots, c.Reason())
}

func (c Capacity) Reason() string {
	if c.Override > 0 {
		return fmt.Sprintf("set by limits.max_parallel_runs, while the box's %s allows %d", c.LimitedBy, c.Computed)
	}
	return "limited by " + c.LimitedBy
}

// Same compares what agentd reads and the units' limits are made of, so an apply that changes nothing restarts nothing.
func (c Capacity) Same(o Capacity) bool {
	return c.Machine.SameHardware(o.Machine) &&
		c.Machine.ExtMemGiB == o.Machine.ExtMemGiB && c.Computed == o.Computed &&
		c.LimitedBy == o.LimitedBy && c.Override == o.Override && c.Slots == o.Slots
}

func ReadCapacity(data []byte) (Capacity, error) {
	var c Capacity
	if err := json.Unmarshal(data, &c); err != nil {
		return Capacity{}, fmt.Errorf("capacity.json is not valid: %w", err)
	}
	if c.Slots < 1 || c.Slots > MaxSlots {
		return Capacity{}, fmt.Errorf("capacity.json: slots %d is outside 1-%d", c.Slots, MaxSlots)
	}
	return c, nil
}
