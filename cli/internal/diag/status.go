// Package diag holds the box's diagnostics: `abox status`, the doctor's checks and `abox run`.
package diag

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// readLimit bounds every file the diagnostics read (the service account's could fill root's memory).
const readLimit = 1 << 20

// statusUnits: the units status shows, the harness's first.
func statusUnits(harness string) []string {
	return slices.DeleteFunc([]string{harness, "abox-agentd.service", "abox-web.service"}, func(u string) bool { return u == "" })
}

type Status struct {
	Text string
	// InvalidManifest: the instance manifest is not abox/instance@1; Text is everything to print.
	InvalidManifest bool
}

// StatusData is `abox status --json`; Render prints it as the text (status_view.go). Daemon is status.json as agentd
// wrote it.
type StatusData struct {
	Version  string         `json:"version"`
	At       time.Time      `json:"at"`
	Manifest StatusManifest `json:"manifest"`
	Account  *StatusAccount `json:"account,omitempty"`
	Tools    string         `json:"tools"`
	Config   *StatusFile    `json:"config,omitempty"`
	Deployed StatusFile     `json:"deployed"`
	Model    *StatusModel   `json:"model,omitempty"`
	// Harness: the deployed configuration's harness by its name, "" for none (no harness is a state); nil (absent) when
	// the box has no deployed configuration.
	Harness *string `json:"harness,omitempty"`
	// OtherHarnesses: the names of the harnesses installed beside the default (abox harness status says each)
	OtherHarnesses []string     `json:"other_harnesses,omitempty"`
	Phase          int          `json:"phase"`
	Units          []StatusUnit `json:"units"`
	Costs          []StatusCost `json:"costs,omitempty"`
	Paused         bool         `json:"paused"`
	PausedFile     string       `json:"paused_file"`
	// PausedSince: on standby, when it began (the file's time, RFC 3339 in UTC)
	PausedSince string `json:"paused_since,omitempty"`
	// StatusFile: "ok", "unreadable", "missing", or "needs-root".
	StatusFile string          `json:"status_file"`
	Daemon     json.RawMessage `json:"daemon,omitempty"`
	// StatusProblem: why status.json, though JSON, is not the document this abox reads.
	StatusProblem string `json:"status_problem,omitempty"`
	// RestartOwed: the restarts owed until the runs in flight are done; absent when none is owed.
	RestartOwed *StatusRestartOwed `json:"restart_owed,omitempty"`
	// Sync: the box's `config sync` and `skills sync` digests (root only), and the client's notice
	Sync *StatusSync `json:"sync,omitempty"`

	// What status says first (status_facts.go): the box's hostname, the harness's sign-in or keys, the seven roles'
	// models, the installed extensions, what the agents do, the runs and the spend.
	Host       string       `json:"host,omitempty"`
	Auth       *StatusAuth  `json:"auth,omitempty"`
	Models     []StatusRole `json:"models,omitempty"`
	Extensions []StatusExt  `json:"extensions,omitempty"`
	// Needs: what the box lacks to start work (ext.BoxNeeds), said also while paused.
	Needs  []ext.Need    `json:"needs,omitempty"`
	Agents *StatusAgents `json:"agents,omitempty"`
	Runs   *StatusRuns   `json:"runs,omitempty"`
	Spend  *StatusSpend  `json:"spend,omitempty"`
	// Client: this machine's part, added by a client (status_view.go)
	Client *StatusClient `json:"client,omitempty"`
}

// StatusRestartOwed is the owed units, in the status line's order, and the runs they wait for.
type StatusRestartOwed struct {
	Units []StatusOwedUnit `json:"units"`
	Runs  int              `json:"runs"`
}

// StatusOwedUnit is one owed restart.
type StatusOwedUnit struct {
	Unit   string `json:"unit"`
	As     string `json:"as,omitempty"`
	Name   string `json:"name"`
	Reason string `json:"reason,omitempty"`
	At     string `json:"at,omitempty"`
}

type StatusManifest struct {
	Path  string `json:"path"`
	State string `json:"state"`
}

type StatusAccount struct {
	Name string `json:"name"`
	UID  string `json:"uid"`
	Home string `json:"home"`
}

type StatusFile struct {
	Path  string `json:"path"`
	State string `json:"state"`
}

type StatusModel struct {
	Ref           string   `json:"ref"`
	Provider      string   `json:"provider,omitempty"`
	KeySealed     bool     `json:"key_sealed"`
	SignIn        bool     `json:"sign_in,omitempty"` // no key: the harness's runs use its sign-in (box.Config.SignIn)
	Notes         []string `json:"notes,omitempty"`
	DaemonProblem string   `json:"daemon_problem,omitempty"`
}

type StatusUnit struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	Enabled string `json:"enabled"`
	// Idle: a harness's service that starts on use rests, inactive while its socket listens (apply.IdleOnUse): no
	// problem, "idle (starts on use)".
	Idle bool `json:"idle,omitempty"`
}

// StatusCost is an installed extension with a model and its cost notice.
type StatusCost struct {
	Extension string `json:"extension"`
	Notice    string `json:"notice"`
}

// Collect looks the box up for `abox status`; root reads the status file without following a link.
func Collect(ctx context.Context, s sys.Session, p box.Paths, root bool, adminConfig string) *StatusData {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	d := &StatusData{Version: buildinfo.Version, At: now(), Tools: p.Tree, PausedFile: p.Paused, Units: []StatusUnit{},
		Host: sys.Hostname(s.Getenv)}

	manifestPath := p.Instance
	d.Manifest = StatusManifest{Path: manifestPath, State: "missing"}
	manifestExists := isRegular(s.FS, manifestPath)
	manifestData, _ := readSmall(s.FS, manifestPath)
	var in box.Instance
	if manifestExists {
		valid := false
		if parsed, err := box.ReadInstance(manifestData); err == nil {
			in, valid = *parsed, parsed.Valid()
		}
		if !valid {
			d.Manifest.State = "invalid"
			return d
		}
		d.Manifest.State = "ok"
	}
	if name := in.Account.Name; name != "" {
		d.Account = &StatusAccount{Name: name, UID: strconv.FormatUint(uint64(in.Account.UID), 10), Home: in.Account.Home}
	}

	if adminConfig != "" {
		d.Config = &StatusFile{Path: adminConfig, State: "missing"}
		if isRegular(s.FS, adminConfig) {
			d.Config.State = "invalid"
			if _, problems := apply.CheckConfigFile(s.FS, adminConfig); problems == nil {
				d.Config.State = "valid"
			}
		}
	}
	deployedExists := isRegular(s.FS, p.ConfigDeployed)
	d.Deployed = StatusFile{Path: p.ConfigDeployed, State: "missing"}
	if deployedExists {
		d.Deployed.State = "present"
	}

	configData, _ := readSmall(s.FS, p.ConfigDeployed)
	cfg := box.ConfigFrom(nil)
	if deployedExists {
		if doc, err := box.ParseDoc(configData); err == nil {
			cfg = box.ConfigFrom(doc)
		}
	}

	b := apply.New(ctx, s, p, root)
	keys := box.Keys{Has: b.Store.Has}
	cat, _ := apply.Catalog(s.FS, p.Tree, p)
	if deployedExists {
		h := harnessName(cat, cfg)
		d.Harness = &h
		d.OtherHarnesses = otherHarnesses(&in, cat, cfg.Harness, apply.HarnessesAt(s.FS, p))
	}
	d.Extensions = extensionsOf(&in, cat, cfg.Harness)
	if state, err := ext.StateOf(&in); err == nil && deployedExists {
		d.Needs = ext.BoxNeeds(cat, state, func(id string) bool { return cfg.Extension(id) != nil })
	}

	statusData, statusExists := readStatusFile(s, p, root)
	statusDoc, err := box.ReadStatusDoc(statusData)
	switch {
	case statusExists && statusData != nil && err == nil:
		d.StatusFile, d.Daemon = "ok", json.RawMessage(statusData)
	case statusExists:
		d.StatusFile, statusDoc = "unreadable", nil
		if statusData != nil && json.Valid(statusData) {
			d.StatusProblem = err.Error()
		}
	case !root && !sys.Executable(p.Home):
		// the service account's home is closed to the admin, so the status file looks missing: only root can tell
		d.StatusFile = "needs-root"
	default:
		d.StatusFile = "missing"
	}

	if deployedExists {
		// no harness, no model: the needs say what to add first
		if cfg.Harness != "" {
			d.Model = &StatusModel{Ref: cfg.Models.Default}
		}
		if m := d.Model; m != nil && m.Ref != "" {
			ref := m.Ref
			id, _ := box.SplitModelRef(ref)
			d.Model.Provider = id
			d.Model.KeySealed = box.ValidProviderID(id) && keys.HasKey(id)
			d.Model.SignIn = !d.Model.KeySealed && cfg.SignIn(id)
			d.Model.Notes = box.LookupModel(cfg, b.Cat, ref).Notes(ref)
			if statusDoc != nil {
				d.Model.DaemonProblem = statusDoc.ModelProblem
			}
		}
		d.Models = rolesOf(cfg, keys)
		d.Auth = authOf(cfg, d.Models)
	}

	d.Phase = 1
	if box.Phase2Present(p, func(path string) bool {
		_, err := s.FS.Stat(path)
		return err == nil
	}) {
		d.Phase = 2
		var units []string
		for _, unit := range statusUnits(apply.HarnessUnitAt(s.FS, p)) {
			if isRegular(s.FS, filepath.Join(p.Systemd, unit)) {
				units = append(units, unit)
			}
		}
		for i, u := range sys.UnitStates(ctx, s.Runner, units...) {
			idle := u.Active == "inactive" && apply.IdleOnUse(ctx, s.Runner, s.FS, p, units[i])
			d.Units = append(d.Units, StatusUnit{Name: units[i], State: u.Active, Enabled: u.Enabled, Idle: idle})
		}
		for _, c := range b.ModelCosts() {
			d.Costs = append(d.Costs, StatusCost{Extension: c.Name, Notice: c.Notice})
		}
		d.Paused = isRegular(s.FS, p.Paused)
		if info, err := s.FS.Stat(p.Paused); err == nil && d.Paused {
			d.PausedSince = info.ModTime().UTC().Format(time.RFC3339)
		}
		if owed, ok := apply.ReadRestartOwed(s.FS, p); ok {
			d.RestartOwed = &StatusRestartOwed{Units: []StatusOwedUnit{}, Runs: len(statusDoc.Holding())}
			for _, u := range owed.Said() {
				d.RestartOwed.Units = append(d.RestartOwed.Units, StatusOwedUnit{Unit: u.Unit, As: u.As, Name: u.Name(), Reason: u.Reason, At: u.At})
			}
		}
	}
	if root {
		d.Sync = syncDigests(s.FS, p)
	}
	d.Agents, d.Runs, d.Spend = d.summary()
	return d
}

// readStatusFile: root reads a bounded regular file through the service home, never a link or a pipe.
func readStatusFile(s sys.Session, p box.Paths, root bool) ([]byte, bool) {
	path := box.AgentdStateFile(p, "status.json")
	if root {
		// a stat follows a link and reads nothing; a file root cannot read through the home is there but unreadable
		there := isRegular(s.FS, path)
		home, err := sys.OpenHome(p.Home, -1, -1)
		if err != nil {
			return nil, there
		}
		defer func() { _ = home.Close() }()
		if info, err := home.Lstat(path); err != nil || !info.Mode().IsRegular() {
			return nil, there
		}
		data, err := home.ReadRegularLimit(path, readLimit)
		if err != nil {
			return nil, true
		}
		return data, true
	}
	if !isRegular(s.FS, path) {
		return nil, false
	}
	data, err := s.FS.ReadFileLimit(path, readLimit)
	if err != nil {
		return nil, true
	}
	return data, true
}

func readSmall(f sys.FS, path string) ([]byte, bool) {
	if !isRegular(f, path) {
		return nil, false
	}
	data, err := f.ReadFileLimit(path, readLimit)
	return data, err == nil
}

func isRegular(f sys.FS, path string) bool {
	info, err := f.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func isDir(f sys.FS, path string) bool {
	info, err := f.Stat(path)
	return err == nil && info.IsDir()
}

// RunsInFlight: the runs status.json lists as holding a slot, whatever agentd's state.
func RunsInFlight(s sys.Session, p box.Paths) int {
	data, ok := readStatusFile(s, p, true)
	if !ok || data == nil {
		return 0
	}
	doc, err := box.ReadStatusDoc(data)
	if err != nil {
		return 0
	}
	return len(doc.Holding())
}

// or is s, or def when s is empty (jq's `.key // DEFAULT` on a typed field: absent and null read as empty).
func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

// jqString is `jq -r '.key // empty'`: null and false read as nothing; an empty string stays empty.
func jqString(v any) string {
	if v == nil || v == false {
		return ""
	}
	return box.Text(v)
}
