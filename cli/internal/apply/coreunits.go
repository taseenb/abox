package apply

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The core's units on the extensions' model. ext.CoreUnits declares each unit's restart_inputs and reload_inputs; the
// core's record (ext.CoreUnitsOf) holds the hash of each input kind each unit last started or reloaded with. decide
// compares it with the box after an apply's steps: a changed restart input restarts the unit (the harness server's
// restart waits for the runs in flight), else a changed reload input reloads it. agentd is reloaded after the server
// restarts. A unit with no record is compared with the box at the apply's start. An action the apply could not finish is
// owed on the unit's record for the next apply. doctor --fix uses the same function as a repair (nothing waits).

// The actions of a unit (Plan.Units).
const (
	ActionRestart = "restart"
	ActionReload  = "reload"
	ActionOwed    = "owed" // the plan's: a restart that waits for the runs in flight
	ActionNone    = "none"
)

// UnitAction is one core unit's action and why (the plan's line and units[] JSON).
type UnitAction struct {
	Unit   string   `json:"unit"`
	Action string   `json:"action"`
	Why    []string `json:"why"`
	// Runs: the runs in flight an owed restart waits for.
	Runs int `json:"runs,omitempty"`
}

const (
	WhyOwed    = "owed by an earlier apply"
	WhyRuntime = "a plugin's runtime"
)

// Line is the unit's plan line ("abox-agentd.service: reload (limits.max_parallel_runs)").
func (a UnitAction) Line() string {
	why := ""
	if len(a.Why) > 0 {
		why = " (" + strings.Join(a.Why, ", ") + ")"
	}
	switch a.Action {
	case ActionOwed:
		return a.Unit + ": restart when " + runsWord(a.Runs) + why
	case ActionNone:
		return a.Unit + ": no change"
	}
	return a.Unit + ": " + a.Action + why
}

func runsWord(n int) string {
	if n == 1 {
		return "1 run finishes"
	}
	return fmt.Sprintf("%d runs finish", n)
}

// CoreInputs hashes each input kind c names as the box holds them now. Never fails: a missing or unreadable file
// hashes as such.
func (b *Units) CoreInputs(c ext.CoreUnit) map[string]string {
	unit := filepath.Join(b.P.Systemd, c.Unit)
	text, _ := b.S.FS.ReadFileLimit(unit, 1<<20)
	out := map[string]string{}
	for _, k := range c.Inputs() {
		h := sha256.New()
		switch {
		case k == ext.InputUnit:
			// a socket-activated unit's socket of the same name is part of it
			b.frameFile(h, unit)
			b.frameFile(h, strings.TrimSuffix(unit, ".service")+".socket")
		case k == ext.InputCredentials:
			for _, line := range strings.Split(string(text), "\n") {
				name, file, ok := strings.Cut(strings.TrimPrefix(line, "LoadCredentialEncrypted="), ":")
				if ok && strings.HasPrefix(line, "LoadCredentialEncrypted=") {
					b.frameFile(h, file)
					frame(h, "credential", []byte(name))
				}
			}
		case strings.HasPrefix(k, ext.InputFile):
			b.frameTree(h, filepath.Join(b.P.Etc, filepath.FromSlash(strings.TrimPrefix(k, ext.InputFile))))
		case k == ext.InputConfigAgentd:
			config, _ := b.S.FS.ReadFile(b.P.ConfigDeployed)
			frame(h, "config", []byte(strings.Join(agentdValues(config, AgentdKeys.Config), "\n")))
		case k == ext.InputCapacityAgentd:
			capacity, _ := b.S.FS.ReadFile(box.CapacityFile(b.P))
			frame(h, "capacity", []byte(strings.Join(agentdValues(capacity, AgentdKeys.Capacity), "\n")))
		case k == ext.InputProviders:
			frame(h, "providers", b.providerSockets())
		}
		out[k] = "sha256:" + hex.EncodeToString(h.Sum(nil))
	}
	return out
}

func (b *Units) frameFile(h hash.Hash, path string) {
	info, err := b.S.FS.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		frame(h, path+" absent", nil)
		return
	}
	data, err := b.S.FS.ReadFile(path)
	if err != nil {
		frame(h, path+" unreadable", []byte(err.Error()))
		return
	}
	frame(h, path, data)
}

func (b *Units) frameTree(h hash.Hash, path string) {
	info, err := b.S.FS.Lstat(path)
	if err != nil || !info.IsDir() {
		b.frameFile(h, path)
		return
	}
	frame(h, "folder", []byte(path))
	_ = b.walkFiles(path, func(rel string) { b.frameFile(h, filepath.Join(path, filepath.FromSlash(rel))) })
}

// providerSockets: SLUG/ID.sock of each extension's socket under /run/abox-svc, one a line, sorted (nil for none):
// agentd's providers reload input. A core contract's folder holds agentd's own socket, never a provider's.
func (b *Units) providerSockets() []byte {
	root := b.P.Root + ext.SvcRoot
	folders, _ := b.S.FS.ReadDir(root)
	var lines []string
	for _, f := range folders {
		if !f.IsDir() || ext.IsCoreFolder(f.Name()) {
			continue
		}
		entries, _ := b.S.FS.ReadDir(filepath.Join(root, f.Name()))
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".sock") {
				lines = append(lines, f.Name()+"/"+e.Name())
			}
		}
	}
	if len(lines) == 0 {
		return nil
	}
	slices.Sort(lines)
	return []byte(strings.Join(lines, "\n") + "\n")
}

// CoreBefore is each core unit's inputs as the box holds them now.
func (b *Units) CoreBefore() map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, c := range b.coreUnits() {
		out[c.Unit] = b.CoreInputs(c)
	}
	return out
}

func (b *Units) coreRecords() map[string]ext.CoreUnitRecord {
	out := map[string]ext.CoreUnitRecord{}
	in, err := box.LoadInstance(b.S.FS, b.P.Instance)
	if err != nil {
		return out
	}
	if units, err := ext.CoreUnitsOf(in); err == nil {
		out = units
	}
	return out
}

func (b *Units) setCoreRecords(change func(units map[string]ext.CoreUnitRecord)) error {
	return b.Record(func(in *box.Instance) error {
		units, err := ext.CoreUnitsOf(in)
		if err != nil {
			units = map[string]ext.CoreUnitRecord{}
		}
		before := fmt.Sprint(units)
		change(units)
		if fmt.Sprint(units) == before {
			return nil
		}
		return ext.SetCoreUnits(in, units)
	})
}

// RecordCoreUnit records that unit started (or reloaded) with what the box holds now, nothing owed, so a caller that
// restarts a core unit outside an apply spares the next apply a restart. A non-core unit is no error.
func (b *Units) RecordCoreUnit(unit string) {
	c, ok := ext.CoreOfUnit(b.coreUnits(), unit)
	if !ok {
		return
	}
	now := b.CoreInputs(c)
	if err := b.setCoreRecords(func(units map[string]ext.CoreUnitRecord) {
		units[unit] = ext.CoreUnitRecord{Inputs: now}
	}); err != nil {
		b.Warn("%v", err)
	}
}

// CoreUnitRecorded reports whether unit has a record: an apply then compares a change made before it with that record,
// not with its own start.
func (b *Units) CoreUnitRecorded(unit string) bool {
	rec, has := b.coreRecords()[unit]
	return has && rec.Inputs != nil
}

// CoreUnitSettled reports whether unit's record matches the box now with nothing owed.
func (b *Units) CoreUnitSettled(unit string) bool {
	c, ok := ext.CoreOfUnit(b.coreUnits(), unit)
	rec, has := b.coreRecords()[unit]
	if !ok || !has || rec.Owed != "" || rec.Inputs == nil {
		return false
	}
	for k, v := range b.CoreInputs(c) {
		if rec.Inputs[k] != v {
			return false
		}
	}
	return true
}

// oweCoreUnit records owe on unit's record, keeping a restart already owed; inputs seed a record that has none.
func (b *Units) oweCoreUnit(unit, owe string, inputs map[string]string) error {
	return b.setCoreRecords(func(units map[string]ext.CoreUnitRecord) {
		rec := units[unit]
		if rec.Owed != ext.OweRestart {
			rec.Owed = owe
		}
		if rec.Inputs == nil {
			rec.Inputs = inputs
		}
		units[unit] = rec
	})
}

// decide: a changed restart input (or an owed restart) restarts; else a changed reload input (or an owed reload)
// reloads. kinds: the inputs that changed.
func decide(c ext.CoreUnit, was, now map[string]string, owed string) (action string, kinds []string) {
	var restart, reload []string
	for _, k := range c.RestartInputs {
		if was[k] != now[k] {
			restart = append(restart, k)
		}
	}
	for _, k := range c.ReloadInputs {
		if was[k] != now[k] {
			reload = append(reload, k)
		}
	}
	switch {
	case len(restart) > 0 || owed == ext.OweRestart:
		return ActionRestart, append(restart, reload...)
	case len(reload) > 0 || owed == ext.OweReload:
		return ActionReload, reload
	}
	return ActionNone, nil
}

// CoreSettle is what one settling of the core's units knows besides the box.
type CoreSettle struct {
	// Before: the inputs at the start, what a unit with no record is compared with.
	Before map[string]map[string]string
	// Config: the deployed configuration before the apply (for a reload's why).
	Config []byte
	// Repair: doctor --fix (systemd reloaded and units enabled by the caller; no wait for runs, an idle unit is not
	// started, no summary line).
	Repair bool
	// Force: units restarted whatever their inputs, with why.
	Force map[string]string
	// Skip: units left as they are.
	Skip map[string]bool
}

// SettleCore decides and records each core unit in ext.CoreUnits order. The error is agentd's refused reload (a
// ReloadRefused: old values stay, the reload is owed) or a failed daemon-reload, returned once every unit is settled.
func (b *Units) SettleCore(s CoreSettle) ([]UnitAction, error) {
	records := b.coreRecords()
	var out []UnitAction
	var refused error
	// a repair's caller reloaded systemd and enabled the units already
	reloaded, restarted := s.Repair, ""
	var reloadFailed error // a failed daemon-reload fails the apply once every unit is settled
	daemonReload := func() {
		if !reloaded {
			reloadFailed = sys.Systemctl(b.ctx(), b.S.Runner, "daemon-reload")
			reloaded = true
		}
	}
	type outcome struct {
		inputs map[string]string
		owed   string
	}
	done := map[string]outcome{}
	owedSaid := false
	deployed, _ := b.S.FS.ReadFile(b.P.ConfigDeployed)
	for _, c := range b.coreUnits() {
		if !b.unitInstalled(c.Unit) || s.Skip[c.Unit] {
			continue
		}
		rec := records[c.Unit]
		was := rec.Inputs
		if was == nil {
			was = s.Before[c.Unit]
		}
		now := b.CoreInputs(c)
		action, kinds := decide(c, was, now, rec.Owed)
		why := whyWords(kinds, s.Config, deployed)
		if rec.Owed != "" && !owedSaid && !s.Repair {
			owedSaid = true
			if rec.Owed == ext.OweRestart && (c.RunsUse || c.Harness != "") && b.coreRestartIsOwed(c.Unit) {
				b.Info("the harness server still needs a restart. An earlier change is waiting for the current runs to finish")
			} else {
				b.Info("restarting the services that an earlier failed apply left on the old configuration")
			}
		}
		if rec.Owed != "" {
			why = append(why, WhyOwed)
		}
		if b.owedByConvergence(c) {
			action, why = ActionRestart, append(why, WhyRuntime)
		}
		if f, ok := s.Force[c.Unit]; ok {
			action, why = ActionRestart, append(why, f)
		}
		if action == ActionNone && restarted != "" && c.Reloads {
			action, why = ActionReload, []string{restarted + " restarted"}
		}
		// a socket-activated unit that does not run (a web UI the admin turned off) reads its inputs when its socket
		// starts it: nothing to restart
		if action == ActionRestart && s.Force[c.Unit] == "" && socketActivated(b.Box, c.Unit) && sys.Systemctl(b.ctx(), b.S.Runner, "is-active", "--quiet", c.Unit) != nil {
			action, why = ActionNone, nil
		}
		a := UnitAction{Unit: c.Unit, Action: action, Why: why}
		switch action {
		case ActionRestart:
			if n := runsUsing(b.Box, c, s.Repair); n > 0 {
				a.Action, a.Runs = ActionOwed, n
				daemonReload()
				if b.deferRestart(c, a, was) {
					b.Deferred = append(b.Deferred, c.Unit)
					out = append(out, a)
					continue
				}
				a.Action, a.Runs = ActionRestart, 0
			}
			b.Info("%s", a.Line())
			daemonReload()
			if b.restartCoreUnit(c, s.Repair) {
				restarted = c.Unit
				done[c.Unit] = outcome{inputs: now}
			} else {
				done[c.Unit] = outcome{inputs: was, owed: ext.OweRestart}
			}
		case ActionReload:
			b.Info("%s", a.Line())
			daemonReload()
			err := b.reload(c.Unit)
			if err == nil {
				done[c.Unit] = outcome{inputs: now}
			} else {
				done[c.Unit] = outcome{inputs: was, owed: ext.OweReload}
			}
			if r := (*ReloadRefused)(nil); errors.As(err, &r) {
				refused = err
			}
		default:
			if !socketActivated(b.Box, c.Unit) && !s.Repair {
				b.Ensure(c.Unit)
			}
			done[c.Unit] = outcome{inputs: now}
		}
		out = append(out, a)
	}
	if len(out) > 0 && !slices.ContainsFunc(out, func(a UnitAction) bool { return a.Action != ActionNone }) && !s.Repair {
		b.Info("the units and the configuration are unchanged, so the server and daemon were not restarted")
	}
	if err := b.setCoreRecords(func(units map[string]ext.CoreUnitRecord) {
		for unit, o := range done {
			units[unit] = ext.CoreUnitRecord{Inputs: o.inputs, Owed: o.owed}
		}
	}); err != nil {
		b.Warn("%v", err)
	}
	if refused == nil {
		refused = reloadFailed
	}
	return out, refused
}

// owedByConvergence: the convergence changed what c runs without changing its inputs (ServerOwed, HarnessesOwed).
func (b *Units) owedByConvergence(c ext.CoreUnit) bool {
	return b.ServerOwed && c.RunsUse || slices.Contains(b.HarnessesOwed, c.Unit)
}

// OweCore, after a failed apply, owes each unit whose inputs changed (or whose plugin runtime was swapped) its action.
func (b *Units) OweCore(before map[string]map[string]string) {
	records := b.coreRecords()
	for _, c := range b.coreUnits() {
		if !b.unitInstalled(c.Unit) {
			continue
		}
		rec := records[c.Unit]
		was := rec.Inputs
		if was == nil {
			was = before[c.Unit]
		}
		action, _ := decide(c, was, b.CoreInputs(c), rec.Owed)
		if b.owedByConvergence(c) {
			action = ActionRestart
		}
		owe := map[string]string{ActionRestart: ext.OweRestart, ActionReload: ext.OweReload}[action]
		if owe == "" || rec.Owed == owe || rec.Owed == ext.OweRestart {
			continue
		}
		if err := b.oweCoreUnit(c.Unit, owe, was); err != nil {
			b.Warn("%v", err)
		}
	}
}

// deferRestart owes c's restart to the runs in flight (owed file and record). False when the owing could not be
// recorded: the restart then happens now.
func (b *Units) deferRestart(c ext.CoreUnit, a UnitAction, was map[string]string) bool {
	if err := b.oweCoreRestart(c.Unit, "config sync changed what the server runs with ("+strings.Join(a.Why, ", ")+")", was); err != nil {
		b.Warn("could not record %s's owed restart: %v. Restarting it now", c.Unit, err)
		return false
	}
	b.Info("%s; new runs wait", a.Line())
	b.Ensure(c.Unit)
	return true
}

// restartCoreUnit enables (unless a repair) and restarts c's unit, waits for the server's port and clears an owed restart.
func (b *Units) restartCoreUnit(c ext.CoreUnit, repair bool) bool {
	switch {
	case repair && sys.Systemctl(b.ctx(), b.S.Runner, "restart", c.Unit) != nil:
		b.Warn("could not restart %s. Run sudo abox doctor", c.Unit)
		return false
	case repair:
		b.Restarted = append(b.Restarted, c.Unit)
	case !b.Restart(c.Unit):
		return false
	}
	if c.RunsUse {
		b.waitForHarness(c.Unit)
	}
	// restarted: owed to the runs no more
	b.ForgetOwed(OwedUnit{Unit: c.Unit})
	return true
}

// Reload reloads unit, agentd's refusal a warning. It reports whether unit runs with what it reads.
func (b *Units) Reload(unit string) bool {
	err := b.reload(unit)
	var refused *ReloadRefused
	if errors.As(err, &refused) {
		b.Warn("%v", err)
	}
	return err == nil
}

var errNotReloaded = errors.New("not reloaded")

// reload runs systemctl reload; an inactive unit is started instead. A reload systemd refuses falls back to one restart
// with a warning. agentd's reload completes when agentd confirms it (awaitAgentdReload); its refusal is a ReloadRefused
// (values in force kept, no restart); no answer within AgentdReloadWait restarts it once.
func (b *Units) reload(unit string) error {
	if !b.unitInstalled(unit) {
		return nil
	}
	if sys.Systemctl(b.ctx(), b.S.Runner, "is-active", "--quiet", unit) != nil {
		b.Ensure(unit)
		if sys.Systemctl(b.ctx(), b.S.Runner, "is-active", "--quiet", unit) == nil {
			return nil
		}
		return errNotReloaded
	}
	sent := b.now()
	if sys.Systemctl(b.ctx(), b.S.Runner, "reload", unit) != nil {
		b.Warn("%s did not reload. Restarting it", unit)
		return b.restartOnce(unit)
	}
	if unit == agentUnit && b.agentdAnswers() {
		switch applied, err := b.awaitAgentdReload(sent); {
		case err != nil:
			return err
		case !applied:
			b.Warn("%s did not answer the reload within %d s. Restarting it", unit, int(AgentdReloadWait/time.Second))
			return b.restartOnce(unit)
		}
	}
	b.Info("%s reloaded", unit)
	b.Reloaded = append(b.Reloaded, unit)
	return nil
}

func (b *Units) restartOnce(unit string) error {
	if b.Restart(unit) {
		return nil
	}
	return errNotReloaded
}

func (b *Units) coreRestartIsOwed(unit string) bool {
	owed, ok := ReadRestartOwed(b.S.FS, b.P)
	return ok && slices.ContainsFunc(owed.Units, OwedUnit{Unit: unit}.same)
}

// runsUsing: the runs a restart of c waits for (never for a repair): every run for the default harness's unit, the
// runs on it for another harness's.
func runsUsing(b *Box, c ext.CoreUnit, repair bool) int {
	switch {
	case repair:
		return 0
	case c.RunsUse:
		return b.RunsInFlightNow()
	case c.Harness != "":
		return RunsInFlightOnHarness(b.ctx(), b.S.Runner, b.P, c.Harness)
	}
	return 0
}

// socketActivated: unit has a same-named socket that starts it, or starts on use (a harness's, StartsOnUse). agentd's
// socket (run-state@1's) never starts it: it stops with agentd (PartOf=), so a stopped agentd is started, not left.
func socketActivated(b *Box, unit string) bool {
	if unit == agentUnit {
		return false
	}
	info, err := b.S.FS.Lstat(filepath.Join(b.P.Systemd, strings.TrimSuffix(unit, ".service")+".socket"))
	return err == nil && info.Mode().IsRegular() || b.startsOnUse(unit)
}

// whyWords: the changed input kinds in the admin's words (file names, changed agentd config keys).
func whyWords(kinds []string, config, now []byte) []string {
	var out []string
	for _, k := range kinds {
		switch {
		case strings.HasPrefix(k, ext.InputFile):
			// a file of a harness's folder by its path there (DIR/commands: commands)
			rel := strings.TrimPrefix(k, ext.InputFile)
			if id, in, ok := strings.Cut(rel, "/"); ok {
				rel = in
				if in == "." { // its whole config folder (a render that names no restart paths)
					rel = id + "'s configuration"
				}
			}
			out = append(out, rel)
		case k == ext.InputConfigAgentd:
			if keys := agentdKeyChanges(config, now); config != nil && len(keys) > 0 {
				out = append(out, keys...)
			} else {
				out = append(out, "configuration")
			}
		case k == ext.InputCapacityAgentd:
			out = append(out, "capacity")
		default:
			out = append(out, k)
		}
	}
	return out
}
