package apply

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// WriteCapacity measures the box and writes box.CapacityFile (runs carried at once), leaving an identical file alone;
// agentd restarts only when its keys change. An unmeasurable box (no /proc/meminfo) gets no file.
func (b *Box) WriteCapacity() error {
	m, err := b.MeasureMachine()
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			b.Warn("could not measure the box to size its parallel runs: %v. agentd runs one job at a time", err)
		}
		return nil
	}
	override, _ := ReadConfig(b.S.FS, b.P.ConfigDeployed).Limits.MaxParallelRuns.Override()
	c := box.ComputeCapacity(m, override, b.now())
	file := box.CapacityFile(b.P)
	var before *box.Capacity
	if data, err := b.S.FS.ReadFile(file); err == nil {
		if old, err := box.ReadCapacity(data); err == nil {
			if old.Same(c) {
				return nil
			}
			before = &old
		}
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := b.WriteRoot(file, append(data, '\n'), 0o644); err != nil {
		return err
	}
	if err := b.Record(func(in *box.Instance) error { in.AddFile(file, "file", ""); return nil }); err != nil {
		return err
	}
	if before == nil || before.Slots != c.Slots {
		b.Info("this box now runs up to %s at once (%s)", runsText(c.Slots), c.Reason())
	}
	return nil
}

func runsText(n int) string {
	if n == 1 {
		return "1 run"
	}
	return strconv.Itoa(n) + " runs"
}

// Capacity is the box's recorded capacity, nil when none.
func (b *Box) Capacity() *box.Capacity { return b.capacity() }

func (b *Box) capacity() *box.Capacity {
	data, err := b.S.FS.ReadFile(box.CapacityFile(b.P))
	if err != nil {
		return nil
	}
	c, err := box.ReadCapacity(data)
	if err != nil {
		return nil
	}
	return &c
}

func (b *Box) MeasureMachine() (box.Machine, error) {
	meminfo, err := b.S.FS.ReadFile(filepath.Join(b.P.Root, "/proc/meminfo"))
	if err != nil {
		return box.Machine{}, err
	}
	total, ok := box.ParseMemTotal(string(meminfo))
	if !ok {
		return box.Machine{}, fmt.Errorf("/proc/meminfo has no MemTotal")
	}
	cores := runtime.NumCPU()
	if res, err := b.S.Runner.Run(b.ctx(), sys.Cmd{Name: "nproc"}); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(res.Stdout))); err == nil && n > 0 {
			cores = n
		}
	}
	probe := b.Agents().Home
	for probe != "/" && probe != "." {
		if info, err := b.S.FS.Stat(probe); err == nil && info.IsDir() {
			break
		}
		probe = filepath.Dir(probe)
	}
	res, err := b.S.Runner.Run(b.ctx(), sys.Cmd{Name: "df", Args: []string{"-Pk", probe}})
	if err != nil {
		return box.Machine{}, fmt.Errorf("df %s: %w", probe, err)
	}
	var free uint64
	if lines := strings.Split(string(res.Stdout), "\n"); len(lines) > 1 {
		if fields := strings.Fields(lines[1]); len(fields) > 3 {
			free, _ = strconv.ParseUint(fields[3], 10, 64)
		}
	}
	return box.Machine{Cores: cores, MemTotalBytes: total, DiskFreeBytes: free * 1024, ExtMemGiB: b.extensionsMemGiB()}, nil
}

// extensionsMemGiB: the configured extensions' resources.mem_gib total.
func (b *Box) extensionsMemGiB() int {
	exts := ReadConfig(b.S.FS, b.P.ConfigDeployed).Extensions
	if exts == nil {
		return 0
	}
	cat, _ := Catalog(b.S.FS, b.Src, b.P)
	total := 0
	for _, e := range exts {
		total += cat[e.ID].MemGiB()
	}
	return total
}
