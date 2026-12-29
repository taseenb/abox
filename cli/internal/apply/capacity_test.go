package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func capacityWorld(t *testing.T, config string) (*world, *systest.FakeRunner) {
	t.Helper()
	w := newWorld(t, config)
	if err := os.MkdirAll(filepath.Join(w.root, "proc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.root, "proc", "meminfo"), []byte("MemTotal:       33554432 kB\nMemFree: 1 kB\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := &systest.FakeRunner{}
	fake.On("nproc").Prints("16\n")
	fake.On("df", "-Pk").Prints("Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 500000000 1000 120586240 1% /\n")
	w.b.S.Runner = fake
	return w, fake
}

// A second apply that measures the same box leaves capacity.json alone (agentd's capacity input reads it).
func TestWriteCapacity(t *testing.T) {
	w, fake := capacityWorld(t, `{"limits": {"max_parallel_runs": "auto"}}`)
	if err := w.b.WriteCapacity(); err != nil {
		t.Fatal(err)
	}
	file := box.CapacityFile(w.b.P)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	c, err := box.ReadCapacity(data)
	if err != nil {
		t.Fatal(err)
	}
	if c.Machine.Cores != 16 || c.Machine.MemTotalBytes != 32<<30 || c.Machine.DiskFreeBytes != 115<<30 || c.Machine.ExtMemGiB != 0 ||
		c.Slots != 7 || c.Computed != 7 || c.LimitedBy != "cpu" || c.Override != 0 {
		t.Errorf("capacity: %+v", c)
	}
	if !fake.Called("nproc") || !fake.Called("df -Pk") {
		t.Errorf("calls: %v", fake.Calls())
	}
	before, _ := os.Stat(file)
	if err := os.Chtimes(file, before.ModTime().Add(-3600e9), before.ModTime().Add(-3600e9)); err != nil {
		t.Fatal(err)
	}
	if err := w.b.WriteCapacity(); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(file); !after.ModTime().Equal(before.ModTime().Add(-3600e9)) {
		t.Error("the same capacity was written again")
	}
}

// The configured extensions' memory (resources.mem_gib) is kept from the runs.
func TestTheConfiguredExtensionsMemoryIsKept(t *testing.T) {
	w, _ := capacityWorld(t, `{"extensions": {"docker": {}, "hindsight": {}}}`)
	m, err := w.b.MeasureMachine()
	if err != nil || m.ExtMemGiB != 2 {
		t.Fatalf("machine %+v %v", m, err)
	}
	if c := box.ComputeCapacity(m, 0, w.b.now()); c.Profile["reserve_mem_gib"] != box.ReserveMemGiB+2 {
		t.Errorf("profile %v", c.Profile)
	}
	w2, _ := capacityWorld(t, `{"extensions": {"docker": {}, "mise": {}}}`)
	if m, err := w2.b.MeasureMachine(); err != nil || m.ExtMemGiB != 0 {
		t.Errorf("extensions without resources: %+v %v", m, err)
	}
}

// The capacity line is said on first write and on a slot change only.
func TestWriteCapacitySaysTheSlots(t *testing.T) {
	w, _ := capacityWorld(t, `{"limits": {"max_parallel_runs": "auto"}}`)
	cores := "16"
	fake := &systest.FakeRunner{}
	fake.On("nproc").Responds(func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(cores + "\n")} })
	fake.On("df", "-Pk").Prints("Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 500000000 1000 120586240 1% /\n")
	w.b.S.Runner = fake
	write := func() string {
		t.Helper()
		w.out.Reset()
		if err := w.b.WriteCapacity(); err != nil {
			t.Fatal(err)
		}
		return w.out.String()
	}
	if got := write(); got != "   this box now runs up to 7 runs at once (limited by cpu)\n" {
		t.Errorf("first written: %q", got)
	}
	if got := write(); got != "" {
		t.Errorf("the same: %q", got)
	}
	cores = "17"
	if got := write(); got != "" {
		t.Errorf("the slots unchanged: %q", got)
	}
	if data, _ := os.ReadFile(box.CapacityFile(w.b.P)); !strings.Contains(string(data), `"cores": 17`) {
		t.Fatalf("the file was not written again: %s", data)
	}
	cores = "4"
	if got := write(); got != "   this box now runs up to 1 run at once (limited by cpu)\n" {
		t.Errorf("down to one: %q", got)
	}
	deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
	if err := os.WriteFile(w.b.P.ConfigDeployed, []byte(strings.Replace(string(deployed), `"auto"`, `3`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := write(); got != "   this box now runs up to 3 runs at once (set by limits.max_parallel_runs, while the box's cpu allows 1)\n" {
		t.Errorf("an override: %q", got)
	}
}

func TestWriteCapacityCarriesTheOverride(t *testing.T) {
	w, _ := capacityWorld(t, `{"limits": {"max_parallel_runs": 3}}`)
	if err := w.b.WriteCapacity(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(box.CapacityFile(w.b.P))
	c, err := box.ReadCapacity(data)
	if err != nil || c.Slots != 3 || c.Computed != 7 || c.Override != 3 {
		t.Errorf("capacity: %+v %v", c, err)
	}
}

func TestWriteCapacityWithoutMeminfo(t *testing.T) {
	w := newWorld(t, `{}`)
	if err := w.b.WriteCapacity(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(box.CapacityFile(w.b.P)); !os.IsNotExist(err) {
		t.Errorf("a file was written: %v", err)
	}
	if strings.TrimSpace(w.err.String()) != "" || strings.TrimSpace(w.out.String()) != "" {
		t.Errorf("output: %q %q", w.out.String(), w.err.String())
	}
}

func TestUnitsFollowTheCapacity(t *testing.T) {
	for _, tc := range []struct {
		name         string
		memKB, cores string
		want         map[string][]string
	}{
		{"cannot be measured", "", "", map[string][]string{
			"abox-workspace.socket":   {"MaxConnections=8"},
			"abox-workspace@.service": {"MemoryMax=4G", "TasksMax=256", "CPUQuota=200%"},
			"abox-agentd.service":     {"MemoryMax=4G", "TasksMax=256", "CPUQuota=200%"},
		}},
		{"small: 2 cores, 4 GiB", "4194304", "2", map[string][]string{
			"abox-workspace.socket":   {"MaxConnections=6"},
			"abox-workspace@.service": {"MemoryMax=2048M", "TasksMax=256", "CPUQuota=100%"},
			"abox-agentd.service":     {"MemoryMax=4G", "TasksMax=256", "CPUQuota=200%"},
		}},
		{"a mini PC: 16 cores, 32 GiB", "33554432", "16", map[string][]string{
			"abox-workspace.socket":   {"MaxConnections=18"},
			"abox-workspace@.service": {"MemoryMax=16384M", "TasksMax=256", "CPUQuota=800%"},
			"abox-agentd.service":     {"MemoryMax=4G", "TasksMax=1024", "CPUQuota=200%"},
		}},
		{"large: 64 cores, 256 GiB", "268435456", "64", map[string][]string{
			"abox-workspace.socket":   {"MaxConnections=26"},
			"abox-workspace@.service": {"MemoryMax=131072M", "TasksMax=256", "CPUQuota=3200%"},
			"abox-agentd.service":     {"MemoryMax=4G", "TasksMax=1536", "CPUQuota=200%"},
		}},
	} {
		w := newWorld(t, `{"limits": {"max_parallel_runs": "auto"}}`)
		if tc.memKB != "" {
			w, _ = capacityWorld(t, `{"limits": {"max_parallel_runs": "auto"}}`)
			if err := os.WriteFile(filepath.Join(w.root, "proc", "meminfo"), []byte("MemTotal: "+tc.memKB+" kB\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			fake := &systest.FakeRunner{}
			fake.On("nproc").Prints(tc.cores + "\n")
			fake.On("df", "-Pk").Prints("Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 500000000 1000 120586240 1% /\n")
			w.b.S.Runner = fake
		}
		if err := w.b.WriteCapacity(); err != nil {
			t.Fatal(err)
		}
		for unit, lines := range tc.want {
			got, err := w.b.RenderUnit(filepath.Join(repo(t), "systemd", unit))
			if err != nil {
				t.Fatalf("%s: %s: %v", tc.name, unit, err)
			}
			text := string(got)
			if strings.Contains(text, "__ABOX_LIMIT_") {
				t.Errorf("%s: %s keeps a placeholder", tc.name, unit)
			}
			for _, line := range lines {
				if !strings.Contains(text, "\n"+line+"\n") {
					t.Errorf("%s: %s has no %q", tc.name, unit, line)
				}
			}
		}
	}
}

// A max_parallel_runs change that changes the slots restarts the server and agentd (their tasks limits follow); one
// that keeps the slots reloads agentd alone.
func TestThePlanSaysTheServerRestartsWhenTheSlotsChange(t *testing.T) {
	for _, c := range []struct {
		name, limit string
		want        []string
	}{
		{"auto to 3", `3`, []string{"abox-opencode.service: restart (slots 7 to 3)",
			"abox-agentd.service: restart (slots 7 to 3, limits.max_parallel_runs, capacity)"}},
		{"auto to the computed 7", `7`, []string{"abox-opencode.service: no change",
			"abox-agentd.service: reload (limits.max_parallel_runs, capacity)"}},
	} {
		w, _ := capacityWorld(t, `{"limits": {"max_parallel_runs": "auto"}, "extensions": {"opencode": {}}}`)
		if err := w.b.WriteCapacity(); err != nil {
			t.Fatal(err)
		}
		for _, u := range []string{serverUnit, agentUnit} {
			writeFile(t, filepath.Join(w.b.P.Systemd, u), "unit\n")
		}
		deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
		changed := strings.Replace(string(deployed), `"max_parallel_runs": "auto"`, `"max_parallel_runs": `+c.limit, 1)
		if changed == string(deployed) {
			t.Fatalf("%s: the test's config has no max_parallel_runs: %s", c.name, deployed)
		}
		source := filepath.Join(w.root, "admin.json")
		if err := os.WriteFile(source, []byte(changed), 0o600); err != nil {
			t.Fatal(err)
		}
		w.out.Reset()
		w.b.diffSummary(source, []byte(changed), nil)
		got := w.out.String()
		for _, line := range c.want {
			if !strings.Contains(got, "   "+line+"\n") {
				t.Errorf("%s: the plan does not say %q:\n%s", c.name, line, got)
			}
		}
	}
}

// A max_parallel_runs of another type is invalid, not absent: no slot change.
func TestAWrongTypedParallelRunsChangesNoSlots(t *testing.T) {
	w, _ := capacityWorld(t, `{}`)
	writeFile(t, box.CapacityFile(w.b.P), `{"slots": 3, "computed": 2, "limited_by": "cores", "override": 3}`+"\n")
	for _, src := range []string{`{"limits":{"max_parallel_runs":true}}`, `{"limits":{"max_parallel_runs":{}}}`, `{"limits":{"max_parallel_runs":[2]}}`} {
		if old, next := w.b.nextCapacity([]byte(src)); old == nil || next != nil {
			t.Errorf("%s: %+v, want the capacity and no change", src, next)
		}
	}
	if _, next := w.b.nextCapacity([]byte(`{"limits":{}}`)); next == nil || next.Slots != 2 {
		t.Errorf("absent: %+v, want the computed 2", next)
	}
}
