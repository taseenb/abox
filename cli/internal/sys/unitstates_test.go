package sys_test

import (
	"context"
	"slices"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// One systemctl show for every unit: its blocks in the order asked, a property systemd left empty in today's words.
func TestUnitStatesAsksSystemdOnce(t *testing.T) {
	f := &systest.FakeRunner{}
	f.On("systemctl", "show").Prints("UnitFileState=enabled\nActiveState=active\n\nActiveState=failed\nUnitFileState=static\n\nActiveState=\nUnitFileState=\n")
	got := sys.UnitStates(context.Background(), f, "a.service", "b.service", "gone.service")
	want := []sys.UnitState{{Active: "active", Enabled: "enabled"}, {Active: "failed", Enabled: "static"}, {Active: "inactive", Enabled: "unknown"}}
	if !slices.Equal(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
	if calls := f.Calls(); !slices.Equal(calls, []string{"systemctl show -p ActiveState -p UnitFileState a.service b.service gone.service"}) {
		t.Errorf("calls %q", calls)
	}
	if !got[0].IsActive() || got[1].IsActive() || got[2].IsActive() {
		t.Errorf("IsActive %+v", got)
	}
	// systemctl that cannot answer: every unit reads inactive, unknown; no unit asks nothing
	fails := &systest.FakeRunner{}
	fails.On("systemctl").Complains("Failed to connect to bus\n").Exits(1)
	if got := sys.UnitStates(context.Background(), fails, "a.service"); !slices.Equal(got, []sys.UnitState{{Active: "inactive", Enabled: "unknown"}}) {
		t.Errorf("%+v", got)
	}
	if got := sys.UnitStates(context.Background(), fails); len(got) != 0 || len(fails.Calls()) != 1 {
		t.Errorf("%+v %q", got, fails.Calls())
	}
}

// A unit's memory: systemd's MemoryCurrent, 0 when it is not set, unknown, or systemctl cannot answer.
func TestUnitMemoryIsSystemdsMemoryCurrent(t *testing.T) {
	for _, c := range []struct {
		out  string
		want uint64
	}{
		{"MemoryCurrent=327155712\n", 327155712},
		{"MemoryCurrent=[not set]\n", 0},
		{"MemoryCurrent=18446744073709551615\n", 0}, // systemd's "infinity": not known
		{"", 0},
	} {
		f := &systest.FakeRunner{}
		f.On("systemctl", "show").Prints(c.out)
		if got := sys.UnitMemory(context.Background(), f, "a.service"); got != c.want {
			t.Errorf("%q: %d, want %d", c.out, got, c.want)
		}
		if calls := f.Calls(); !slices.Equal(calls, []string{"systemctl show --timestamp=utc -p MemoryCurrent a.service"}) {
			t.Errorf("calls %q", calls)
		}
	}
	fails := &systest.FakeRunner{}
	fails.On("systemctl").Complains("Failed to connect to bus\n").Exits(1)
	if got := sys.UnitMemory(context.Background(), fails, "a.service"); got != 0 {
		t.Errorf("systemctl failing: %d", got)
	}
}
