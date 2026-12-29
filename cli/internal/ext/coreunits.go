package ext

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/jsonx"
)

// The core's long-running units: each unit, what it reads at start (RestartInputs) and on reload (ReloadInputs), and
// whether the agents' runs use it (its restart waits for them). What each last started or reloaded with is recorded in
// the instance manifest (CoreUnitsOf), which apply compares with the box.

// The kinds of a core unit's inputs, each hashed by apply.Box.CoreInputs:
const (
	// InputUnit: the rendered unit's text (and its socket's)
	InputUnit = "unit"
	// InputCredentials: the ciphertext of each LoadCredentialEncrypted= credential
	InputCredentials = "credentials"
	// InputFile: InputFile+P, file P of /etc/abox; a folder's every file
	InputFile = "file:"
	// InputConfigAgentd, InputCapacityAgentd: what agentd reads of the configuration and capacity.json
	// (apply.AgentdKeys)
	InputConfigAgentd   = "config:agentd"
	InputCapacityAgentd = "capacity:agentd"
	// InputProviders: the providers' sockets (a provider added or removed)
	InputProviders = "providers"
)

// What an apply owes a core unit whose action it could not finish, honoured by the next apply.
const (
	OweRestart = "restart"
	OweReload  = "reload"
)

// CoreUnit is one long-running core unit: whether it reloads (ExecReload=), whether the runs use it, its inputs.
// RunsUse is the default harness's unit (the server agentd works with, its limits and port); Harness names another
// harness's unit, which a run may be on: its restart, too, waits for the runs on it.
type CoreUnit struct {
	Unit          string
	Reloads       bool
	RunsUse       bool
	Harness       string
	RestartInputs []string
	ReloadInputs  []string
}

// HarnessUnit: the system unit of m's agent-harness@1 provider (abox-ID or abox-ID-NAME); "" when none. The engine
// writes and restarts it for its own inputs; the core restarts it for what the core writes that it reads
// (HarnessInputs) and around an upgrade, but never names it: it is the active harness manifest's.
func HarnessUnit(m *Manifest) string {
	if m == nil {
		return ""
	}
	p, ok := m.Provides[HarnessContract]
	if !ok || p.Service == "" {
		return ""
	}
	return m.UnitBase(p.Service) + ".service"
}

// ActiveHarness: the box's harness as its record holds its consented manifest: the configured harness id when installed
// and providing agent-harness@1, else the one installed harness when there is exactly one; nil otherwise.
func ActiveHarness(in *box.Instance, id string) *Manifest {
	if in == nil {
		return nil
	}
	state, err := StateOf(in)
	if err != nil {
		return nil
	}
	return ActiveHarnessIn(state, id)
}

// ActiveHarnessIn: ActiveHarness over an instance's extensions' state. Of two installed harnesses, neither stands in
// for an id that names none of them.
func ActiveHarnessIn(state State, id string) *Manifest {
	if m := installedHarness(state, id); m != nil {
		return m
	}
	if all := InstalledHarnesses(state, ""); len(all) == 1 {
		return all[0]
	}
	return nil
}

// InstalledHarnesses: every harness state holds (installedHarness), def's first when installed, then by id.
func InstalledHarnesses(state State, def string) []*Manifest {
	var out []*Manifest
	if m := installedHarness(state, def); m != nil {
		out = append(out, m)
	}
	for _, id := range sortedKeys(state) {
		if id == def {
			continue
		}
		if m := installedHarness(state, id); m != nil {
			out = append(out, m)
		}
	}
	return out
}

// installedHarness: state's record of id as a harness's consented manifest: settled, a trusted extension's, providing
// agent-harness@1; nil otherwise.
func installedHarness(state State, id string) *Manifest {
	i, ok := state[id]
	// a harness is a trusted extension: an outside record never is one, whatever it provides
	if !ok || !i.Settled() || i.Origin != OriginAbox {
		return nil
	}
	if m := RecordedOr(i, nil); HarnessUnit(m) != "" {
		m.Origin = i.Origin
		return m
	}
	return nil
}

// ActiveHarnessUnit: the box's harness unit; with no record naming one, the unit id's own service would have
// (abox-ID.service); "" with no id or when id's record is an outside extension's.
func ActiveHarnessUnit(in *box.Instance, id string) string {
	if m := ActiveHarness(in, id); m != nil {
		return HarnessUnit(m)
	}
	if id == "" || outsideRecord(in, id) {
		return ""
	}
	return unitNamespace(id) + ".service"
}

// outsideRecord: in holds a non-abox record of id. Security: the fallback unit name is a trusted harness's only; an
// outside extension with a release harness's id is never ordered, restarted or shown as the harness.
func outsideRecord(in *box.Instance, id string) bool {
	if in == nil {
		return false
	}
	state, err := StateOf(in)
	if err != nil {
		return false
	}
	i, ok := state[id]
	return ok && i.Origin != OriginAbox
}

// CoreUnitsFor: the core's units in decision order: the harness's unit first ("" none), then the one the runs use
// (agentd reconnects: reloaded after the harness restarts), then the reloading one, then the rest, the other harnesses'
// last (no run uses them, and agentd reloads for no restart of theirs). inputs: the harness's restart inputs.
func CoreUnitsFor(harness string, inputs []string, others ...CoreUnit) []CoreUnit {
	var out []CoreUnit
	if harness != "" {
		out = append(out, CoreUnit{Unit: harness, RunsUse: true, RestartInputs: inputs})
	}
	out = append(out,
		CoreUnit{Unit: "abox-agentd.service", Reloads: true, RestartInputs: []string{InputUnit, InputCredentials},
			ReloadInputs: []string{InputConfigAgentd, InputCapacityAgentd, InputProviderEnv, InputProviders}},
		CoreUnit{Unit: "abox-web.service", RestartInputs: []string{InputUnit, InputCredentials}})
	return append(out, others...)
}

// InputProviderEnv: provider-env, which the default harness's unit and agentd read (another harness reads its own).
const InputProviderEnv = InputFile + "provider-env"

// HarnessRestartKey: the instance manifest's core part holding, by harness id, the config paths its last render named
// as read at start.
const HarnessRestartKey = "harness_restart"

// HarnessRestartOf: harness id's last restart paths (none without a record).
func HarnessRestartOf(in *box.Instance, id string) []string {
	var all map[string][]string
	if in == nil {
		return nil
	}
	if v := corePart(in, HarnessRestartKey); v == nil || json.Unmarshal(v, &all) != nil {
		return nil
	}
	return all[id]
}

// SetHarnessRestart records harness id's restart paths (none removes the entry).
func SetHarnessRestart(in *box.Instance, id string, paths []string) error {
	all := map[string][]string{}
	if v := corePart(in, HarnessRestartKey); v != nil {
		if err := json.Unmarshal(v, &all); err != nil {
			return fmt.Errorf("the instance manifest's %s.%s: %v", CoreKey, HarnessRestartKey, err)
		}
	}
	if len(paths) == 0 {
		delete(all, id)
	} else {
		all[id] = slices.Clone(paths)
	}
	if len(all) == 0 {
		return setCorePart(in, HarnessRestartKey, nil)
	}
	return setCorePart(in, HarnessRestartKey, all)
}

// Inputs: every input kind c names, restart inputs first.
func (c CoreUnit) Inputs() []string {
	return append(slices.Clone(c.RestartInputs), c.ReloadInputs...)
}

// CoreOfUnit: the core unit named unit among units.
func CoreOfUnit(units []CoreUnit, unit string) (CoreUnit, bool) {
	for _, c := range units {
		if c.Unit == unit {
			return c, true
		}
	}
	return CoreUnit{}, false
}

// CoreKey: the core's place in the instance manifest, {"core": {"units": {...}}}, read by part: an unknown part is kept
// unread.
const CoreKey = "core"

// CoreUnitsKey: the core units' records, by unit: records, not effects (nothing undoes them).
const CoreUnitsKey = "units"

// CoreUnitRecord: Inputs: the "sha256:"+hex of each input kind it last started or reloaded with. Owed: what an apply
// decided and could not do (OweRestart, OweReload), done by the next apply.
type CoreUnitRecord struct {
	Inputs map[string]string `json:"inputs,omitempty"`
	Owed   string            `json:"owed,omitempty"`
}

// CoreUnitsOf: the instance manifest's core unit records, by unit.
func CoreUnitsOf(in *box.Instance) (map[string]CoreUnitRecord, error) {
	v := corePart(in, CoreUnitsKey)
	if v == nil {
		return map[string]CoreUnitRecord{}, nil
	}
	out := map[string]CoreUnitRecord{}
	if err := jsonx.Strict(v, &out); err != nil {
		return nil, fmt.Errorf("the instance manifest's %s.%s: %v", CoreKey, CoreUnitsKey, err)
	}
	return out, nil
}

func corePart(in *box.Instance, key string) []byte {
	var core map[string]json.RawMessage
	if json.Unmarshal(in.Core, &core) != nil || core[key] == nil || string(core[key]) == "null" {
		return nil
	}
	return core[key]
}

// SetCoreUnits writes the core units' records; none removes the key.
func SetCoreUnits(in *box.Instance, units map[string]CoreUnitRecord) error {
	if len(units) == 0 {
		return setCorePart(in, CoreUnitsKey, nil)
	}
	return setCorePart(in, CoreUnitsKey, units)
}

func setCorePart(in *box.Instance, key string, v any) error {
	core := map[string]json.RawMessage{}
	if len(in.Core) > 0 {
		if err := json.Unmarshal(in.Core, &core); err != nil {
			return fmt.Errorf("the instance manifest's %s: %v", CoreKey, err)
		}
	}
	if v == nil {
		delete(core, key)
	} else {
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		core[key] = data
	}
	if len(core) == 0 {
		in.Core = nil
		return nil
	}
	data, err := json.Marshal(core)
	if err != nil {
		return err
	}
	in.Core = data
	return nil
}
