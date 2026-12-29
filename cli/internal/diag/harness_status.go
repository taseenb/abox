package diag

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"sort"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// HarnessStatus: `abox harness status`'s facts: the default harness and each installed one, read from
// the box's files, status.json and systemd, never by asking a harness (an idle one stays idle). The op adds what diag
// cannot read (ops: the sessions, the runs and spend of today, the doctor's rows).
type HarnessStatus struct {
	Default   string         `json:"default"`
	Harnesses []HarnessState `json:"harnesses"`
	// Checked: the doctor's rows were asked (harness status ID, -v): each block is in full, its Checks said
	Checked bool `json:"checked,omitempty"`
}

// HarnessState: one installed harness. A harness is a release extension (ext.Trusted): its pins move with abox, so
// none has an update of its own to show.
type HarnessState struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Default bool         `json:"default"`
	Version string       `json:"version"`
	Pins    []HarnessPin `json:"pins"`
	// Models: its roles (StatusRole's; UsesDefault marks those on its default model). Credential: what its runs use
	// (nil: no default model). MissingKeys: the providers its models name that have no key and no sign-in.
	Models      []StatusRole `json:"models"`
	Credential  *StatusAuth  `json:"credential,omitempty"`
	MissingKeys []string     `json:"missing_keys"`
	// Signin: its sign-in's end, from the file its manifest declares, when its runs use the sign-in (signinOf; nil:
	// not read, or the file cannot tell).
	Signin *SigninEnd `json:"signin,omitempty"`
	// Service: its unit; Server: the person's session server (abox-dev-ID.service).
	Service HarnessUnit `json:"service"`
	Server  HarnessUnit `json:"server"`
	// Sessions: the person's sessions open on it; Runs: agentd's runs on it (in flight, ended today) and today's spend.
	Sessions int         `json:"sessions"`
	Runs     HarnessRuns `json:"runs"`
	// Plugins: the plugins the installed extensions give it; MCPServers: the agents' MCP servers (every harness gets
	// each); Unwired: installed extensions with harness blocks but none for it (they do not reach its agents).
	Plugins    []string `json:"plugins"`
	MCPServers []string `json:"mcp_servers"`
	Unwired    []string `json:"unwired"`
	// Checks: the doctor's rows about it that are not ok, when asked (harness status ID, -v).
	Checks []Check `json:"checks,omitempty"`
}

// HarnessPin: a package its manifest pins, and the version installed ("" none).
type HarnessPin struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Installed string `json:"installed"`
	Pinned    bool   `json:"pinned"`
}

// HarnessUnit: a unit and its state: active, idle (starts on use: apply.IdleWords), inactive, failed, or missing (no
// unit file). MemoryBytes: an active unit's memory as systemd counts it (its children's too, such as a harness's own
// second server), omitted when not known.
type HarnessUnit struct {
	Unit        string `json:"unit"`
	State       string `json:"state"`
	MemoryBytes uint64 `json:"memory_bytes,omitempty"`
}

// HarnessRuns: runs in flight on the harness, runs that ended today (UTC) and today's spend: its runs' and its
// sessions'.
type HarnessRuns struct {
	Running    int     `json:"running"`
	EndedToday int     `json:"ended_today"`
	SpendToday float64 `json:"spend_today_usd"`
}

// HarnessFacts: each installed harness's state, by id (the names' order: none first by rank); only (an id)
// keeps that one.
func HarnessFacts(ctx context.Context, s sys.Session, p box.Paths, root bool, only string) *HarnessStatus {
	out := &HarnessStatus{Harnesses: []HarnessState{}}
	cfg := apply.ReadConfig(s.FS, p.ConfigDeployed)
	out.Default = cfg.Harness
	in, _ := box.LoadInstance(s.FS, p.Instance)
	state, _ := ext.StateOf(in)
	cat, _ := apply.Catalog(s.FS, p.Tree, p)
	b := apply.New(ctx, s, p, root)
	keys := box.Keys{Has: b.Store.Has}
	ids := apply.HarnessesAt(s.FS, p)
	slices.Sort(ids)
	var running []box.RunStatus
	if data, ok := readStatusFile(s, p, root); ok && data != nil {
		if doc, err := box.ReadStatusDoc(data); err == nil {
			running = doc.Runs
		}
	}
	read := func(path string) ([]byte, error) { return s.FS.ReadFileLimit(path, readLimit) }
	for _, id := range ids {
		if only != "" && id != only {
			continue
		}
		m := ext.RecordedOr(state[id], cat[id])
		h := HarnessState{ID: id, Name: id, Default: id == cfg.Harness, Version: state[id].Version, Pins: []HarnessPin{},
			MissingKeys: []string{}, Plugins: []string{}, MCPServers: []string{}, Unwired: []string{}}
		if m != nil {
			h.Name = cmp.Or(m.Name, id)
			if m.Packages != nil {
				for _, n := range m.Packages.Npm {
					version, pinned := n.Installed(read, filepath.Join(p.Root, n.Dir()))
					name, _, ok := n.For(runtime.GOARCH) // abox runs on the box: its arch is the box's
					if !ok {
						name = n.Name
					}
					h.Pins = append(h.Pins, HarnessPin{Name: name, Version: n.Version, Installed: version, Pinned: pinned})
				}
			}
		}
		hc := cfg.ForHarness(id)
		h.Models = rolesOf(hc, keys)
		h.Credential = authOf(hc, h.Models)
		if h.Credential != nil && h.Credential.Mode == "sign-in" {
			h.Signin = signinOf(func() string { return b.Agents().Home }, root, m, sessionNow(s))
		}
		for _, r := range h.Models {
			if provider, _ := box.SplitModelRef(r.Ref); r.Key == "missing" && !slices.Contains(h.MissingKeys, provider) {
				h.MissingKeys = append(h.MissingKeys, provider)
			}
		}
		h.Service = unitOf(ctx, s, p, ext.ActiveHarnessUnit(in, id), false)
		h.Server = unitOf(ctx, s, p, box.DevServerUnit(id), true)
		for _, r := range running {
			if cmp.Or(r.Harness, cfg.Harness) == id && r.Waiting == nil {
				h.Runs.Running++
			}
			if cmp.Or(r.Harness, cfg.Harness) == id {
				h.Runs.SpendToday += numberOf(r.CostUSD)
			}
		}
		h.Plugins, h.MCPServers, h.Unwired = wiringOf(cfg, cat, id)
		out.Harnesses = append(out.Harnesses, h)
	}
	return out
}

// unitOf: unit's state as systemd says it, and an active one's memory; an inactive unit a listening socket starts is
// idle (apply.IdleOnUse). A unit with no file is missing, unless it is transient (the person's server: systemd-run's,
// inactive when gone).
func unitOf(ctx context.Context, s sys.Session, p box.Paths, unit string, transient bool) HarnessUnit {
	u := HarnessUnit{Unit: unit, State: "missing"}
	if unit == "" || !transient && !isRegular(s.FS, filepath.Join(p.Systemd, unit)) {
		return u
	}
	states := sys.UnitStates(ctx, s.Runner, unit)
	if len(states) == 0 {
		return u
	}
	u.State = cmp.Or(states[0].Active, "inactive")
	if u.State == "inactive" && apply.IdleOnUse(ctx, s.Runner, s.FS, p, unit) {
		u.State = "idle"
	}
	if u.State == "active" {
		u.MemoryBytes = sys.UnitMemory(ctx, s.Runner, unit)
	}
	return u
}

// wiringOf: the plugins the configured extensions give harness h, the agents' MCP servers, and the configured
// extensions with harness blocks but none for h.
func wiringOf(cfg *box.Config, cat ext.Catalog, h string) (plugins, mcp, unwired []string) {
	plugins, mcp, unwired = []string{}, []string{}, []string{}
	for _, id := range slices.Sorted(maps.Keys(cat)) {
		m := cat[id]
		if m == nil || cfg.Extension(id) == nil {
			continue
		}
		for _, pl := range m.HarnessPlugins(h) {
			plugins = append(plugins, pl.Name)
		}
		if m.Agents != nil {
			for name := range m.Agents.MCPServers {
				mcp = append(mcp, name)
			}
		}
		if len(m.Harness) > 0 && m.Harness[h] == nil {
			unwired = append(unwired, cmp.Or(m.Name, id))
		}
	}
	sort.Strings(mcp)
	return plugins, mcp, unwired
}

// numberOf: a status number as a float, 0 when it is not one.
func numberOf(n json.Number) float64 {
	v, err := n.Float64()
	if err != nil {
		return 0
	}
	return v
}
