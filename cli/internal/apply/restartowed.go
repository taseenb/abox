package apply

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Restarts that wait for no run in flight. A unit the runs use (ext.CoreUnit's RunsUse; every extension service as
// agents) restarts at once when no run is in flight or agentd is stopped. Otherwise it is owed: the owed file (root's,
// RestartOwedFile) lists it, agentd queues new runs while the file exists and writes its idle signal once none is in
// flight, and abox-restart-owed.path starts RestartOwedUnits, which re-checks both itself. A first start, and a stop at
// an extension's removal, are never deferred.

const statusReadLimit = 1 << 20

// OwedUnit is one owed restart: the unit, its manager (As "agents": the agents' user manager; empty: the system's),
// why, and since when.
type OwedUnit struct {
	Unit   string `json:"unit"`
	As     string `json:"as,omitempty"`
	Reason string `json:"reason"`
	At     string `json:"at"`
}

// Name is the unit as status says it ("docker (agents)" for an agents' unit).
func (u OwedUnit) Name() string {
	if u.As == ext.AsAgents {
		return strings.TrimSuffix(u.Unit, ".service") + " (agents)"
	}
	return u.Unit
}

func (u OwedUnit) same(o OwedUnit) bool { return u.Unit == o.Unit && u.As == o.As }

// RestartOwed is the owed file, {"units": [...]}, each unit once in first-owed order. Only RestartOwedUnits acts on it;
// agentd, status and doctor read it.
type RestartOwed struct {
	Units []OwedUnit `json:"units"`
	// Harness: the harness's unit (HarnessUnitAt), said first and restarted last; a file naming no unit means its restart.
	// Not in the file.
	Harness string `json:"-"`
}

// Names: the owed units as status says them, the server first, then the agents'. They restart in the reverse order.
func (o RestartOwed) Names() []string {
	var out []string
	for _, u := range o.Said() {
		out = append(out, u.Name())
	}
	return out
}

// Said: the owed units in Names order.
func (o RestartOwed) Said() []OwedUnit { return o.sorted(2, 0) }

// Ordered: the agents' units first (the runs use them through the server), then the system units, the server last.
func (o RestartOwed) Ordered() []OwedUnit { return o.sorted(0, 2) }

// sorted: the owed units in a stable order, the agents' units ranked agents, the server harness, the others 1.
func (o RestartOwed) sorted(agents, harness int) []OwedUnit {
	rank := func(u OwedUnit) int {
		switch {
		case u.As == ext.AsAgents:
			return agents
		case u.Unit == o.Harness:
			return harness
		}
		return 1
	}
	out := slices.Clone(o.Units)
	slices.SortStableFunc(out, func(a, b OwedUnit) int { return rank(a) - rank(b) })
	return out
}

// runsInFlight counts agentd's status.json runs that hold a server session (every phase but "waiting"; with waiting,
// those too); with harness, those on it only (each run's harness). It never follows a link out of the service
// account's home and reads a regular file of at most 1 MiB; 0 when unreadable.
func runsInFlight(p box.Paths, harness string, waiting bool) int {
	home, err := sys.OpenHome(p.Home, -1, -1)
	if err != nil {
		return 0
	}
	defer func() { _ = home.Close() }()
	data, err := home.ReadRegularLimit(box.AgentdStateFile(p, "status.json"), statusReadLimit)
	if err != nil {
		return 0
	}
	var doc struct {
		Runs []struct {
			Phase   any    `json:"phase"`
			Harness string `json:"harness"`
		} `json:"runs"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return 0
	}
	n := 0
	for _, r := range doc.Runs {
		if phase, _ := r.Phase.(string); (waiting || phase != "waiting") && (harness == "" || r.Harness == harness) {
			n++
		}
	}
	return n
}

// RunsInFlightNow: runsInFlight, or 0 when agentd is not active (its runs are recovered at start). systemd is asked only
// when the status shows a run.
func (b *Units) RunsInFlightNow() int { return RunsInFlightOn(b.ctx(), b.S.Runner, b.P) }

// RunsInFlightOn is RunsInFlightNow for a caller without a Box (the upgrade's refusal).
func RunsInFlightOn(ctx context.Context, run sys.Runner, p box.Paths) int {
	return RunsInFlightOnHarness(ctx, run, p, "")
}

// RunsInFlightOnHarness is RunsInFlightOn for the runs on harness id only ("": every run): another harness's unit
// restarts, and ext.remove removes it, only when none is on it.
func RunsInFlightOnHarness(ctx context.Context, run sys.Runner, p box.Paths, id string) int {
	return runsWhileActive(ctx, run, p, runsInFlight(p, id, false))
}

// RunsHeldOnHarness is RunsInFlightOnHarness with the runs waiting for a slot too: they start on the harness later, so
// a removal waits for them, where a restart does not.
func RunsHeldOnHarness(ctx context.Context, run sys.Runner, p box.Paths, id string) int {
	return runsWhileActive(ctx, run, p, runsInFlight(p, id, true))
}

// runsWhileActive: n, or 0 when agentd is not active (its runs are recovered at start); systemd is asked only for n > 0.
func runsWhileActive(ctx context.Context, run sys.Runner, p box.Paths, n int) int {
	if n > 0 && sys.Systemctl(cmp.Or[context.Context](ctx, context.Background()), run, "is-active", "--quiet", agentUnit) != nil {
		return 0
	}
	return n
}

// ServerRestartWaits is what is said when the server's restart is owed.
func ServerRestartWaits(n int) string {
	if n == 1 {
		return "the harness server restarts when the running run finishes; new runs wait"
	}
	return fmt.Sprintf("the harness server restarts when the %d running runs finish; new runs wait", n)
}

// RestartOwedLine is the status and doctor line ("restart owed: abox-HARNESS.service, docker (agents) (2 runs running)").
func RestartOwedLine(names []string, n int) string {
	line := "restart owed"
	if len(names) > 0 {
		line += ": " + strings.Join(names, ", ")
	}
	if n == 1 {
		return line + " (1 run running)"
	}
	return fmt.Sprintf("%s (%d runs running)", line, n)
}

// ReadRestartOwed reads the owed file's units. A file that is not this JSON is still owed: it names no unit and
// RestartOwedUnits restarts the server for it.
func ReadRestartOwed(files sys.FS, p box.Paths) (RestartOwed, bool) {
	path := box.RestartOwedFile(p)
	info, err := files.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return RestartOwed{}, false
	}
	var owed RestartOwed
	if data, err := files.ReadFileLimit(path, 64<<10); err == nil {
		_ = json.Unmarshal(data, &owed)
	}
	owed.Units = slices.DeleteFunc(owed.Units, func(u OwedUnit) bool { return u.Unit == "" })
	owed.Harness = HarnessUnitAt(files, p)
	return owed, true
}

// OweRestart lists u in the owed file (root's, 0644), stamped now when u.At is empty. A unit listed already keeps its
// original entry.
func (b *Units) OweRestart(u OwedUnit) error {
	owed, _ := ReadRestartOwed(b.S.FS, b.P)
	if slices.ContainsFunc(owed.Units, u.same) {
		return nil
	}
	if u.At == "" {
		u.At = b.now().UTC().Format(time.RFC3339)
	}
	owed.Units = append(owed.Units, u)
	return b.writeOwed(owed)
}

func (b *Units) writeOwed(owed RestartOwed) error {
	doc, err := json.Marshal(owed)
	if err != nil {
		return err
	}
	return b.WriteRoot(box.RestartOwedFile(b.P), append(doc, '\n'), 0o644)
}

// ForgetOwed removes u (by unit and manager) from the owed file; the file, and agentd's idle signal, go with its last unit.
func (b *Units) ForgetOwed(u OwedUnit) {
	owed, ok := ReadRestartOwed(b.S.FS, b.P)
	if !ok {
		return
	}
	listed := len(owed.Units)
	owed.Units = slices.DeleteFunc(owed.Units, u.same)
	switch {
	case len(owed.Units) == 0 && (listed > 0 || u.same(OwedUnit{Unit: owed.Harness})):
		b.remove(box.RestartOwedFile(b.P))
		b.ForgetIdle()
	case len(owed.Units) < listed:
		if err := b.writeOwed(owed); err != nil {
			b.Warn("could not write %s: %v", box.RestartOwedFile(b.P), err)
		}
	}
}

// OweServerRestart owes the server's restart in the owed file and on its record, so the next apply restarts it at once
// if no run is in flight then.
func (b *Units) OweServerRestart(reason string) error {
	return b.oweCoreRestart(b.HarnessUnit(), reason, nil)
}

func (b *Units) oweCoreRestart(unit, reason string, was map[string]string) error {
	if err := b.OweRestart(OwedUnit{Unit: unit, Reason: reason}); err != nil {
		return err
	}
	return b.oweCoreUnit(unit, ext.OweRestart, was)
}

// ForgetIdle removes agentd's idle signal, never following a link out of the service account's home.
func (b *Units) ForgetIdle() {
	home, err := sys.OpenHome(b.P.Home, -1, -1)
	if err != nil {
		return
	}
	defer func() { _ = home.Close() }()
	if err := home.Remove(box.IdleFile(b.P)); err != nil {
		b.Warn("could not remove %s: %v", box.IdleFile(b.P), err)
	}
}

// restartServerNow: daemon-reload, restart the server, wait for its port, then reload agentd. The owed entry goes
// before agentd reloads so agentd does not wait for it.
func (b *Units) restartServerNow() bool {
	if err := sys.Systemctl(b.ctx(), b.S.Runner, "daemon-reload"); err != nil {
		b.Warn("%v. Run sudo abox doctor", err)
		return false
	}
	unit := b.HarnessUnit()
	if !b.Restart(unit) {
		return false
	}
	b.waitForHarness(unit)
	b.ForgetOwed(OwedUnit{Unit: unit})
	b.RecordCoreUnit(unit)
	b.Reload(agentUnit)
	return true
}

// RestartOwedUnits is abox-restart-owed.service's work. agentd's idle signal is only a doorbell, removed whatever
// follows (else the path unit restarts this at once): a unit restarts only if the root-owned owed file lists it and
// status.json shows no run in flight. Order: agents' units, system units, the server last, then agentd reloaded. A unit
// that did not restart stays listed (agentd rings again at its next idle tick). It reports whether a unit restarted.
func (b *Units) RestartOwedUnits() bool {
	b.ForgetIdle()
	owed, ok := ReadRestartOwed(b.S.FS, b.P)
	if !ok {
		b.Info("no restart is owed, so there is nothing to do")
		return false
	}
	if len(owed.Units) == 0 {
		owed.Units = []OwedUnit{{Unit: owed.Harness}}
	}
	if n := b.RunsInFlightNow(); n > 0 {
		b.Info("%s. Each one restarts when no run is in flight. New runs wait until then", RestartOwedLine(owed.Names(), n))
		return false
	}
	restarted := false
	for _, u := range owed.Ordered() {
		if u.Reason != "" {
			b.Info("no run is in progress. Restarting %s (%s)", u.Name(), u.Reason)
		} else {
			b.Info("no run is in progress. Restarting %s", u.Name())
		}
		switch {
		case u.As == ext.AsAgents:
			if !b.asAgentsOK(b.S.Out, b.S.Err, "systemctl", "--user", "restart", u.Unit) {
				b.Warn("could not restart the agents' %s. Run sudo abox doctor", u.Unit)
				continue
			}
			b.Info("the agents' %s restarted", u.Unit)
			b.ForgetOwed(u)
		case u.Unit == owed.Harness:
			if !b.restartServerNow() {
				continue
			}
		default:
			if err := sys.Systemctl(b.ctx(), b.S.Runner, "daemon-reload"); err != nil {
				b.Warn("%v. Run sudo abox doctor", err)
				continue
			}
			if !b.Restart(u.Unit) {
				continue
			}
			b.ForgetOwed(u)
			b.RecordCoreUnit(u.Unit)
		}
		restarted = true
	}
	return restarted
}

// InstallRestartOwed installs the owed restarts' units and enables their path unit.
func (b *Units) InstallRestartOwed() error {
	if err := b.installUnits(box.RestartOwedServiceUnit, box.RestartOwedPathUnit); err != nil {
		return err
	}
	if err := b.ReloadSystemd(); err != nil {
		return err
	}
	if b.Enable(box.RestartOwedPathUnit, true) != nil {
		b.Warn("could not start %s. Run sudo abox doctor", box.RestartOwedPathUnit)
	}
	return nil
}
