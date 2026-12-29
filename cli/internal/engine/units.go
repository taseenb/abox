package engine

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func (e *Extensions) unitText(unit string) string {
	data, _ := e.S.FS.ReadFile(filepath.Join(e.P.Systemd, unit))
	return string(data)
}

// renderInput: what m's services are rendered with: models resolved when a service lists one (a *modelError when one
// cannot run), and the sandbox only when m has system services (made with lay; a plan's render makes nothing).
func (e *Extensions) renderInput(m *ext.Manifest, options map[string]any, lay bool) (ext.RenderInput, error) {
	in := ext.RenderInput{Values: e.values(options), Tree: e.P.Tree,
		Credstore: e.P.Credstore, Root: e.P.Root, Sealed: e.sealed}
	if used := m.ServiceModels(); len(used) > 0 {
		models, err := e.resolvedModels(m, options, used)
		if err != nil {
			return in, err
		}
		in.Models = models
	}
	if len(m.ServiceUnits()) == 0 {
		return in, nil
	}
	if m.HasAgentsProvider() {
		agents, err := e.providerAccount()
		if err != nil {
			return in, err
		}
		in.Agents = agents
		if ext.IsHarness(m) {
			in.Agents.Hidden = append(ext.HomePaths(e.agentsAccount().Home, e.Cat.HiddenFrom(m.ID)), e.Cat.HiddenRun(e.P.Root, m.ID)...)
			in.Agents.Walled, in.Agents.Root = true, e.P.Root
			if lay && e.B != nil {
				if err := e.makeHiddenFolders(); err != nil {
					return in, err
				}
			}
		}
		if e.B != nil {
			// a harness besides the default reads its own provider-env and loads its own models' keys
			in.Agents.ProviderEnv = e.B.ProviderEnvOf(m.ID)
			for _, pair := range box.CredentialPairs(e.B.ProviderConfigOf(m.ID), e.B.Keys(), e.P.Credstore) {
				in.HarnessKeys = append(in.HarnessKeys, pair.Name)
			}
		}
	}
	sandbox := e.sandbox
	if !lay {
		sandbox = e.sandboxOf
	}
	s, err := sandbox(m)
	if err != nil {
		return in, err
	}
	in.Sandbox = &s
	return in, nil
}

// makeHiddenFolders makes the release's every harness's folders in the agents' home before a harness's unit is written
// (apply.Box.MakeHiddenFolders).
func (e *Extensions) makeHiddenFolders() error { return e.B.MakeHiddenFolders(e.Cat) }

// providerAccount: what an agents' provider's system unit is rendered with: the agents' account, the extensions'
// agents.path and agents.env, the admin's home it hides, and the server limits.
func (e *Extensions) providerAccount() (ext.AgentsAccount, error) {
	a := e.agentsAccount()
	state, err := e.State()
	if err != nil {
		return ext.AgentsAccount{}, err
	}
	path, env := state.Agents()
	var capacity *box.Capacity
	if e.B != nil {
		capacity = e.B.Capacity()
	}
	return ext.AgentsAccount{User: a.User, Group: a.Group, Path: path, Env: env, AdminHome: e.P.Home, DevHome: e.devAccount().Home,
		Limits: box.UnitLimitsOf(capacity), Skills: box.SkillsStore(e.P), ProviderEnv: box.ProviderEnvFile(e.P),
		HarnessPort: e.P.HarnessPort}, nil
}

// sealed: the credential is in the box's store (a supplied one's units load it only then).
func (e *Extensions) sealed(name string) bool {
	return e.B != nil && e.B.Store != nil && e.B.Store.Has(name)
}

// writeUnits writes m's system units, all journaled first (a failed write leaves none unrecorded for a removal to
// miss); it returns them and the ones whose text changed.
func (e *Extensions) writeUnits(id string, m *ext.Manifest, in ext.RenderInput) (map[string]string, []string, error) {
	units, err := m.RenderAll(in)
	if err != nil {
		return nil, nil, err
	}
	var entries []ext.Entry
	for _, u := range sortedKeys(units) {
		entries = append(entries, entry(ext.KindUnit, u))
	}
	if len(entries) > 0 {
		if err := e.assert(id, entries...); err != nil {
			return nil, nil, err
		}
	}
	changed, err := e.writeUnitFiles(units)
	if err != nil {
		return nil, nil, err
	}
	if len(changed) > 0 {
		if err := sys.Systemctl(e.Ctx, e.S.Runner, "daemon-reload"); err != nil {
			return nil, nil, err
		}
	}
	return units, changed, nil
}

func (e *Extensions) startedInputs(id string, m *ext.Manifest, units map[string]string) (map[string]string, error) {
	digest, err := e.digest(id)
	if err != nil {
		return nil, err
	}
	return m.StartedInputs(units, digest, e.readCredential)
}

// inputsDrift: the installed extension's started system units whose inputs differ from its record, rendered without
// making anything. Nothing when the record holds no inputs or a render or read fails (the converge says why).
func (e *Extensions) inputsDrift(id string, inst ext.Installed, options map[string]any) []string {
	m := e.Cat[id]
	if m == nil || e.B == nil || len(inst.Inputs) == 0 || len(m.StartedUnits()) == 0 {
		return nil
	}
	in, err := e.renderInput(m, options, false)
	if err != nil {
		return nil
	}
	units, err := m.RenderAll(in)
	if err != nil {
		return nil
	}
	now, err := e.startedInputs(id, m, units)
	if err != nil {
		return nil
	}
	return ext.InputsChanged(inst.Inputs, now)
}

// writeUnitFiles writes each unit whose text differs; it returns the changed units.
func (e *Extensions) writeUnitFiles(units map[string]string) ([]string, error) {
	var changed []string
	for _, u := range sortedKeys(units) {
		dest := filepath.Join(e.P.Systemd, u)
		if old, err := e.S.FS.ReadFile(dest); err != nil || string(old) != units[u] {
			if err := e.B.WriteRoot(dest, []byte(units[u]), 0o644); err != nil {
				return nil, err
			}
			changed = append(changed, u)
		}
	}
	return changed, nil
}

// socketsFirst: m's started units, its sockets before its services.
func socketsFirst(m *ext.Manifest) []string {
	units := m.StartedUnits()
	slices.SortStableFunc(units, func(a, b string) int {
		return boolInt(!strings.HasSuffix(a, ".socket")) - boolInt(!strings.HasSuffix(b, ".socket"))
	})
	return units
}

// startUnits enables and starts m's started units (restarting changed ones), sockets first: a service gets its
// listening descriptors only once its socket is active. systemd refuses to start a socket while its service runs, so a
// changed socket's service is stopped before the socket restarts and starts again in its turn.
func (e *Extensions) startUnits(m *ext.Manifest, changed []string) error {
	for _, u := range socketsFirst(m) {
		if m.OnUseUnit(u) {
			if err := e.startOnUse(m, u, changed); err != nil {
				return err
			}
			continue
		}
		verb := "start"
		if slices.Contains(changed, u) && !e.owesProviderRestart(m, u) {
			verb = "restart"
			if service, ok := m.SocketService(u); ok && sys.Systemctl(e.Ctx, e.S.Runner, "stop", service) != nil {
				return e.stopped(fmt.Errorf("could not stop %s to restart %s", service, u))
			}
		}
		if sys.Systemctl(e.Ctx, e.S.Runner, "enable", u) != nil || sys.Systemctl(e.Ctx, e.S.Runner, verb, u) != nil {
			return e.stopped(fmt.Errorf("could not enable and %s %s", verb, u))
		}
		if verb == "restart" {
			e.B.Restarted = append(e.B.Restarted, u)
		}
	}
	return nil
}

// The health wait: after the converge starts an extension's units, GET /health on each provided contract's endpoint
// every HealthPoll until it answers 2xx-3xx, within the service's timeout (default HealthTimeout), each request HealthAsk.
const (
	HealthPoll    = 2 * time.Second
	HealthAsk     = 5 * time.Second
	HealthTimeout = 60 * time.Second
	// awayAsks: the answers in a row that say that the provider's host is away before the wait goes on without it.
	awayAsks = 3
	// HealthJournal: journal lines per system unit a timed-out wait shows.
	HealthJournal = 40
)

func (e *Extensions) waitHealthy(m *ext.Manifest, options map[string]any, changed []string) error {
	for _, k := range slices.Sorted(maps.Keys(m.Provides)) {
		if !healthOwed(m, k, changed) {
			continue
		}
		if err := e.waitContract(m, k, options); err != nil {
			return err
		}
	}
	return nil
}

// waitContract waits for m's endpoint of contract k to answer; a timeout fails the converge like a failed start, with
// the endpoint and the services' journal tails. A provider that serves without its credential, or whose host is away, is
// a warning. Bounded by both its poll count and the clock.
func (e *Extensions) waitContract(m *ext.Manifest, k string, options map[string]any) error {
	// GET /health on the socket systemd holds for the provider (as root, like the doctor): a provider handed that socket
	// never makes its own endpoint; a URL provider is asked on its URL
	sock := e.P.Root + ext.SvcSocket(m.ID, k)
	endpoint, err := m.ProvideURL(k, options)
	if err != nil {
		return e.stopped(fmt.Errorf("provides.%s.url: %w", k, err))
	}
	ask := func() (bool, string) { return e.askSocket(sock) }
	url := "GET /health on " + sock
	if endpoint != "" {
		ask = func() (bool, string) { return sys.AskHealth(e.Ctx, e.S.Web(), endpoint, HealthAsk) }
		url = "GET " + endpoint + "/health"
	}
	timeout := HealthTimeout
	if t := m.HealthWait(k); t > 0 {
		timeout = time.Duration(t) * time.Second
	}
	now := e.S.Now
	if now == nil {
		now = time.Now
	}
	sleep, start, last, away := sleepOr(e.Sleep), now(), "", 0
	for waited := time.Duration(0); ; waited += HealthPoll {
		if e.Stop != nil && e.Stop.Err() != nil {
			return fmt.Errorf("%w (waiting for %s)", sys.ErrInterrupted, url)
		}
		ok, why := ask()
		if hint, unset := strings.CutPrefix(why, NotConfigured); unset {
			e.B.Warn("%s answers, %s%s", url, NotConfigured, hint)
			return nil
		}
		if ok {
			if waited > 0 {
				e.B.Info("%s answers", url)
			}
			return nil
		}
		last = why
		ended := waited+HealthPoll > timeout || now().Sub(start) >= timeout
		if strings.HasPrefix(why, HostAway) {
			if away++; ended || away == awayAsks {
				e.B.Warn("%s answers, but %s. To check it later, run sudo abox doctor", url, strings.TrimSuffix(why, "."))
				return nil
			}
		} else {
			away = 0
		}
		if ended {
			break
		}
		if waited == 0 {
			e.B.Info("waiting for %s to answer (up to %d seconds)", url, int(timeout/time.Second))
		}
		sleep(HealthPoll)
	}
	return e.stopped(fmt.Errorf("%s did not answer within %d seconds (%s)%s", url, int(timeout/time.Second), last, e.journalTail(m)))
}

func (e *Extensions) journalTail(m *ext.Manifest) string {
	var b strings.Builder
	for _, u := range m.ServiceUnits() {
		if strings.HasSuffix(u, ".service") {
			b.WriteString(e.unitJournal(u))
		}
	}
	return b.String()
}

func (e *Extensions) unitJournal(u string) string {
	res, err := e.S.Runner.Run(e.Ctx, sys.Cmd{Name: "journalctl", Args: []string{"-u", u, "-n", strconv.Itoa(HealthJournal), "--no-pager"}})
	text := ""
	if err == nil {
		text = strings.TrimRight(string(res.Stdout), "\n")
	}
	return fmt.Sprintf("\njournalctl -u %s (the last %d lines):", u, HealthJournal) + indented(text)
}

// indented: text's lines indented four spaces ("(nothing)" for none).
func indented(text string) string {
	if text == "" {
		return "\n    (nothing)"
	}
	var b strings.Builder
	for _, l := range strings.Split(text, "\n") {
		b.WriteString("\n    " + l)
	}
	return b.String()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// agentsServices writes m's agents' service units into the agents' user manager, records them, and enables and starts
// each (restarting changed ones).
func (e *Extensions) agentsServices(id string, m *ext.Manifest, in ext.RenderInput) error {
	units, err := m.RenderAgents(in)
	if err != nil || len(units) == 0 {
		return err
	}
	home, err := e.B.AgentsHome()
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	dir := filepath.Join(e.B.Agents().Home, ".config", "systemd", "user")
	if err := home.EnsureDir(dir, 0o755); err != nil {
		return err
	}
	names := sortedKeys(units)
	var entries []ext.Entry
	for _, u := range names {
		entries = append(entries, entry(ext.KindUserUnit, u))
	}
	if err := e.assert(id, entries...); err != nil {
		return err
	}
	var changed []string
	for _, u := range names {
		dest := filepath.Join(dir, u)
		if old, err := home.ReadRegularLimit(dest, 1<<20); err != nil || string(old) != units[u] {
			if err := home.WriteFile(dest, []byte(units[u]), 0o644); err != nil {
				return err
			}
			changed = append(changed, u)
		}
	}
	if len(changed) > 0 && !e.asAgents("daemon-reload") {
		return errors.New("systemctl --user daemon-reload failed for the agents")
	}
	return e.startAgents(id, names, changed)
}

// startAgents enables and starts id's agents' units, restarting changed ones, but not under runs in flight.
func (e *Extensions) startAgents(id string, names, changed []string) error {
	for _, u := range names {
		verb := "start"
		if slices.Contains(changed, u) && !e.owesAgentsRestart(id, u) {
			verb = "restart"
		}
		if !e.asAgents("enable", u) || !e.asAgents(verb, u) {
			return fmt.Errorf("could not enable and %s the agents' %s", verb, u)
		}
	}
	return nil
}

// owesProviderRestart: an agents' provider (the harness) serves the runs in flight, so a running one keeps what it has
// and its restart is owed until none is.
func (e *Extensions) owesProviderRestart(m *ext.Manifest, u string) bool {
	if !m.HasAgentsProvider() || !strings.HasSuffix(u, ".service") ||
		sys.Systemctl(e.Ctx, e.S.Runner, "is-active", "--quiet", u) != nil {
		return false
	}
	n := e.B.RunsInFlightNow()
	if n == 0 {
		return false
	}
	why := "extension " + m.ID + ": its unit changed"
	if err := e.B.OweRestart(apply.OwedUnit{Unit: u, Reason: why}); err != nil {
		e.B.Warn("could not record that %s must restart (%v), so it restarts now", u, err)
		return false
	}
	e.B.Info("%s; new runs wait", apply.UnitAction{Unit: u, Action: apply.ActionOwed, Why: []string{why}, Runs: n}.Line())
	return true
}

// owesAgentsRestart: the runs use every agents' service, so with runs in flight a running one keeps what it has and its
// restart is owed (apply's owed file). A unit not running starts now: a first start is never deferred. It reports
// whether the restart is owed.
func (e *Extensions) owesAgentsRestart(id, u string) bool {
	if !e.asAgents("is-active", "--quiet", u) {
		return false
	}
	n := e.B.RunsInFlightNow()
	if n == 0 {
		return false
	}
	why := "extension " + id + ": its unit changed"
	if err := e.B.OweRestart(apply.OwedUnit{Unit: u, As: ext.AsAgents, Reason: why}); err != nil {
		e.B.Warn("could not record that the agents' %s must restart (%v), so it restarts now", u, err)
		return false
	}
	owed := apply.OwedUnit{Unit: u, As: ext.AsAgents}
	e.B.Info("%s; new runs wait", apply.UnitAction{Unit: owed.Name(), Action: apply.ActionOwed, Why: []string{why}, Runs: n}.Line())
	return true
}
