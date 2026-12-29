package diag

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// What status says first, as data: the harness's sign-in or keys, the eight roles' models, the extensions, what
// the agents do, the runs and the spend. The agents, the runs and the spend come from Collect's other fields, the
// rest is the box's to say.

// StatusAuth is how the harness's runs authenticate: "sign-in" (the harness's subscription), "api-key" (a key for the
// harness's subscription provider), "keys" (the configured models' providers with a sealed key), or "none" (the default
// model's provider has neither: no work starts).
type StatusAuth struct {
	Mode      string   `json:"mode"`
	Providers []string `json:"providers,omitempty"`
}

// StatusRole is one role's model: Ref without its variant, Variant apart. A role with none set uses the default
// (UsesDefault). Key: "sealed", "sign-in" or "missing" (none for a role on the default or a default not set).
type StatusRole struct {
	Role        string `json:"role"`
	Ref         string `json:"ref,omitempty"`
	Variant     string `json:"variant,omitempty"`
	UsesDefault bool   `json:"uses_default,omitempty"`
	Key         string `json:"key,omitempty"`
}

// StatusExt is an installed extension by its display name; Failed: its last apply failed (the next one resumes it).
type StatusExt struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Failed  bool   `json:"failed,omitempty"`
	Harness bool   `json:"harness,omitempty"`
}

// StatusAgents is what the agents do: "working" (Doing: each run's phase and thread), "idle", "standby" (Doing: the runs
// still working), "waiting" (Detail: what agentd waits for), "error" (Detail), "not-running" (agentd's unit is not
// active; Detail: its state), "no-status", "needs-root" (the run state is root's), "unknown", or agentd's own word.
type StatusAgents struct {
	State  string   `json:"state"`
	Doing  []string `json:"doing,omitempty"`
	Detail string   `json:"detail,omitempty"`
}

// StatusRuns: the runs holding a slot, the queue, the slots and what limits them (LimitedBy: agentd's word, cpu or ram;
// SetBy: the limit that set them; Problem: why there is one slot).
type StatusRuns struct {
	Running   int    `json:"running"`
	Queued    int    `json:"queued"`
	Slots     int    `json:"slots,omitempty"`
	LimitedBy string `json:"limited_by,omitempty"`
	SetBy     string `json:"set_by,omitempty"`
	Problem   string `json:"problem,omitempty"`
}

// StatusSpend: "limited" (TodayUSD of LimitUSD), "no-limit" (the day's cap is unset), or "unlimited" (the default model
// is unpriced, Why: "sign-in", "no-price" or "unpriced": the caps do not count it). RunUSD: the one run in flight's cost
// (of RunLimitUSD); InFlight: the runs in flight when more than one.
type StatusSpend struct {
	Mode        string `json:"mode"`
	Why         string `json:"why,omitempty"`
	TodayUSD    string `json:"today_usd,omitempty"`
	LimitUSD    string `json:"limit_usd,omitempty"`
	RunUSD      string `json:"run_usd,omitempty"`
	RunLimitUSD string `json:"run_limit_usd,omitempty"`
	InFlight    int    `json:"in_flight,omitempty"`
}

// statusRoles: the roles in status's order, abox model's eight rows (an unset abox: abox ask uses the default).
var statusRoles = append([]string{"default", "small", "abox"}, box.Roles...)

// rolesOf: each role's model as configured, its key as model show says it.
func rolesOf(cfg *box.Config, keys box.Keys) []StatusRole {
	out := make([]StatusRole, 0, len(statusRoles))
	for _, role := range statusRoles {
		ref := ""
		switch role {
		case "default":
			ref = cfg.Models.Default
		case "small":
			ref = cfg.Models.Small
		case "abox":
			ref = cfg.Models.Abox
		default:
			for _, r := range cfg.Models.Roles {
				if r.ID == role {
					ref = r.Value
				}
			}
		}
		r := StatusRole{Role: role}
		switch {
		case ref == "" && role != "default":
			r.UsesDefault = true
		case ref != "":
			_, _, r.Variant, _ = box.ParseModelRef(ref)
			r.Ref, r.Key = box.StripVariant(ref), keyOf(cfg, keys, ref)
		}
		out = append(out, r)
	}
	return out
}

func keyOf(cfg *box.Config, keys box.Keys, ref string) string {
	id, _ := box.SplitModelRef(ref)
	switch {
	case box.ValidProviderID(id) && keys.HasKey(id):
		return "sealed"
	case cfg.SignIn(id):
		return "sign-in"
	}
	return "missing"
}

// authOf: the default model's key decides; a harness with a subscription on a key says "api-key", another lists the
// providers whose keys are sealed. nil with no default model.
func authOf(cfg *box.Config, roles []StatusRole) *StatusAuth {
	if len(roles) == 0 || roles[0].Ref == "" {
		return nil
	}
	id, _ := box.SplitModelRef(roles[0].Ref)
	switch {
	case roles[0].Key == "sign-in":
		return &StatusAuth{Mode: "sign-in", Providers: []string{id}}
	case roles[0].Key == "missing":
		return &StatusAuth{Mode: "none", Providers: []string{id}}
	case cfg.SignIn(id):
		return &StatusAuth{Mode: "api-key", Providers: []string{id}}
	}
	var sealed []string
	for _, r := range roles {
		if p, _ := box.SplitModelRef(r.Ref); r.Key == "sealed" && !slices.Contains(sealed, p) {
			sealed = append(sealed, p)
		}
	}
	return &StatusAuth{Mode: "keys", Providers: sealed}
}

// extensionsOf: the installed extensions (a failed apply's too), the harness first, then by name.
func extensionsOf(in *box.Instance, cat ext.Catalog, harness string) []StatusExt {
	state, err := ext.StateOf(in)
	if err != nil || len(state) == 0 {
		return nil
	}
	out := make([]StatusExt, 0, len(state))
	for id, inst := range state {
		name := id
		if m := ext.RecordedOr(inst, cat[id]); m != nil && m.Name != "" {
			name = m.Name
		}
		out = append(out, StatusExt{ID: id, Name: name, Failed: inst.Status == ext.StatusFailed, Harness: id == harness})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Harness != out[j].Harness {
			return out[i].Harness
		}
		if a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name); a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// daemonDoc: status.json as agentd wrote it; empty when there is none or it cannot be read.
func (d *StatusData) daemonDoc() *box.StatusDoc {
	if len(d.Daemon) > 0 {
		if doc, err := box.ReadStatusDoc(d.Daemon); err == nil && doc != nil {
			return doc
		}
	}
	return &box.StatusDoc{}
}

// summary: the agents, the runs and the spend, from the box's units, its kill switch, status.json and the default model.
func (d *StatusData) summary() (*StatusAgents, *StatusRuns, *StatusSpend) {
	doc := d.daemonDoc()
	return agentsOf(d, doc), runsOf(d, doc), spendOf(d, doc)
}

func agentsOf(d *StatusData, doc *box.StatusDoc) *StatusAgents {
	if d.Phase < 2 {
		return nil
	}
	for _, u := range d.Units {
		if u.Name == agentdUnit && u.State != "active" {
			return &StatusAgents{State: "not-running", Detail: u.State}
		}
	}
	var doing []string
	for _, run := range doc.Runs {
		if run.Phase == "waiting" {
			doing = append(doing, or(run.Thread, "?")+" waits")
		} else {
			doing = append(doing, or(run.Phase, "running")+" "+or(run.Thread, "?"))
		}
	}
	switch {
	case d.Paused:
		return &StatusAgents{State: "standby", Doing: doing}
	case d.StatusFile == "needs-root":
		return &StatusAgents{State: "needs-root"}
	case d.StatusFile != "ok" && d.StatusFile != "unreadable":
		return &StatusAgents{State: "no-status"}
	}
	switch doc.State {
	case "running":
		return &StatusAgents{State: "working", Doing: doing}
	case "paused": // agentd's own word for the box on standby (it has not yet seen the file go)
		return &StatusAgents{State: "standby", Doing: doing}
	case "waiting":
		return &StatusAgents{State: "waiting", Doing: doing, Detail: or(doc.Waiting, "a provider")}
	case "error":
		return &StatusAgents{State: "error", Detail: or(doc.Error, "unknown")}
	case "":
		return &StatusAgents{State: "unknown"}
	}
	return &StatusAgents{State: doc.State}
}

func runsOf(d *StatusData, doc *box.StatusDoc) *StatusRuns {
	if d.Phase < 2 || d.StatusFile != "ok" {
		return nil
	}
	r := &StatusRuns{Running: len(doc.Holding()), Queued: len(doc.Queue)}
	if c := doc.Capacity; c != nil {
		r.Slots, _ = strconv.Atoi(or(c.Slots.String(), "1"))
		switch override := c.Override.String(); {
		case c.Problem != "":
			r.Problem = c.Problem
		case override != "" && override != "0":
			r.SetBy, r.LimitedBy = "limits.max_parallel_runs", c.LimitedBy
		default:
			r.LimitedBy = c.LimitedBy
		}
	}
	return r
}

// spendOf: the default model unpriced (the harness's sign-in, no price, or the harness says it reports no cost) makes
// the spend unlimited (the caps do not count it); else the day's spend against its cap, from status.json.
func spendOf(d *StatusData, doc *box.StatusDoc) *StatusSpend {
	if m := d.Model; m != nil && m.Ref != "" {
		switch {
		case m.SignIn:
			return &StatusSpend{Mode: "unlimited", Why: "sign-in"}
		case slices.ContainsFunc(m.Notes, func(n string) bool { return strings.Contains(n, "has no price") }):
			return &StatusSpend{Mode: "unlimited", Why: "no-price"}
		case slices.ContainsFunc(doc.UnpricedModels, func(u string) bool { return box.StripVariant(u) == box.StripVariant(m.Ref) }):
			return &StatusSpend{Mode: "unlimited", Why: "unpriced"}
		}
	}
	spent := doc.SpendToday(d.At.UTC().Format("2006-01-02"))
	if spent == "" {
		return nil
	}
	s := &StatusSpend{Mode: "limited", TodayUSD: spent, LimitUSD: positive(doc.BudgetDayUSD.String())}
	if s.LimitUSD == "" {
		s.Mode = "no-limit"
	}
	switch holding := doc.Holding(); {
	case len(holding) == 1 && holding[0].CostUSD.String() != "":
		s.RunUSD, s.RunLimitUSD = holding[0].CostUSD.String(), positive(doc.BudgetRunUSD.String())
	case len(holding) > 1:
		s.InFlight = len(holding)
	}
	return s
}

// positive: a cap as written, "" when unset, zero or negative (no limit).
func positive(n string) string {
	if f, err := strconv.ParseFloat(n, 64); err != nil || f <= 0 {
		return ""
	}
	return n
}
