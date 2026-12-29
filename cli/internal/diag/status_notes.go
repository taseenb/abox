package diag

import (
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/render"
)

// notes: the problems (✗) and warnings (!) said after the box's rows, each with its command: the default model's key
// and the daemon's word on it, the other roles' keys, a unit not running, agentd's error and warnings, the sources and
// the repo host, the rate limit, a stale heartbeat, the owed restarts, the unpriced models, a skill the store lists with
// no folder, and a client's owed syncs.
func (v *view) notes() {
	d := v.d
	if m := d.Model; m != nil && m.Ref == "" {
		v.fail("No default model is set. Run %s", v.hint("model set default <provider/model>"))
	}
	if m := d.Model; m != nil && m.Ref != "" {
		if id := clean(m.Provider); !m.KeySealed && !m.SignIn {
			v.fail("No key for provider %s, which the default model uses. Run %s", id, v.hint("provider login "+id))
		}
		if m.DaemonProblem != "" {
			v.fail("The agents cannot use the model (%s). Run %s to check it", clean(m.DaemonProblem), v.hint("doctor"))
		}
	}
	for _, r := range d.Models {
		if id, _ := box.SplitModelRef(r.Ref); r.Role != "default" && r.Key == "missing" {
			v.warn("No key for provider %s, which the %s model uses. Run %s", clean(id), clean(r.Role), v.hint("provider login "+clean(id)))
		}
	}
	for _, u := range d.Units {
		if u.Name != agentdUnit && u.State != "active" && !u.Idle {
			v.fail("%s is %s. Run %s to repair it", clean(u.Name), clean(u.State), v.hint("doctor --fix"))
		}
	}
	if a := v.agentsNow; a != nil && a.State == "error" {
		v.fail("agentd: %s", clean(a.Detail))
	}
	if d.Phase >= 2 && (d.StatusFile == "ok" || d.StatusFile == "unreadable") {
		v.daemonNotes(d.daemonDoc())
	}
	if r := d.RestartOwed; r != nil {
		names := make([]string, 0, len(r.Units))
		for _, u := range r.Units {
			names = append(names, clean(u.Name))
		}
		line := apply.RestartOwedLine(names, r.Runs)
		v.warn("%s%s; new runs wait", strings.ToUpper(line[:1]), line[1:])
	}
	if s := d.Sync; s != nil {
		for _, name := range s.SkillsMissing {
			v.warn("Skill %s is listed but missing on the box. Run %s to remove it", clean(name), v.hint("skills remove "+clean(name)))
		}
	}
	if s := d.Sync; s != nil && d.Client != nil {
		for _, o := range s.Owed {
			what := clean(o.What)
			if what != "" {
				what = strings.ToUpper(what[:1]) + what[1:]
			}
			v.warn("%s changed %s. Run %s", what, clean(o.Where), v.hint(clean(o.What)+" sync"))
		}
	}
}

// daemonNotes: what status.json says that needs a person (agentd's words, made one line each).
func (v *view) daemonNotes(doc *box.StatusDoc) {
	d := v.d
	if d.StatusProblem != "" {
		v.warn("%s. The versions of agentd and abox may differ. Run %s to check them", clean(d.StatusProblem), v.hint("doctor"))
	}
	if doc.Reload != nil && doc.Reload.Error != "" {
		v.warn("agentd: %s", clean(doc.Reload.Error))
	}
	for _, text := range doc.Warnings {
		if text != "" {
			v.warn("agentd: %s", clean(text))
		}
	}
	if d.Paused {
		return
	}
	if doc.State == "running" && doc.Error != "" {
		v.warn("%s", clean(doc.Error))
	}
	if until := doc.RateLimitedUntil; until != "" {
		if t, ok := render.ParseTimestamp(until); ok && t.After(d.At) {
			extra := ""
			if doc.RateLimitScope != "" {
				extra = ", " + clean(doc.RateLimitScope)
			}
			v.warn("%s rate limited, so discovery is paused until %s (attempt %s%s)", clean(statusHost(doc)), clean(until),
				clean(or(doc.RateLimitAttempts.String(), "?")), extra)
		}
	}
	for _, name := range sortedKeys(doc.Sources) {
		source, n := doc.Sources[name], clean(name)
		// agentd's states: ok, error, rate-limited (the rate limit's own line says that)
		switch {
		case source.Error != "" && source.Error != doc.Error:
			v.warn("%s: %s", n, clean(source.Error))
		case source.State == "error" && source.Error == "":
			v.warn("%s: error", n)
		}
		for _, slug := range sortedKeys(source.Repos) {
			v.warn("%s: %s is not served (%s). Run %s to see why", n, clean(slug), clean(source.Repos[slug]), v.hint("ext status "+n))
		}
	}
	if h := doc.RepoHost; h != nil && h.State != "" && h.State != "ok" && h.State != "rate-limited" && (h.State != "error" || doc.Error == "") {
		v.warn("Repo host %s: %s", clean(or(h.Name, "?")), clean(h.State))
	}
	heartbeat := or(doc.Heartbeat, doc.UpdatedAt)
	if hb, ok := render.ParseTimestamp(heartbeat); ok && heartbeat != "" && doc.State != "paused" {
		if seconds := d.At.Unix() - hb.Unix(); seconds > 120 {
			v.warn("The status heartbeat is stale (%s). Run %s to check it", render.Age(seconds), v.hint("doctor"))
		}
	}
	if s := v.spendNow; s == nil || s.Why != "sign-in" {
		for _, m := range doc.UnpricedModels {
			if d.Model == nil || box.StripVariant(m) != box.StripVariant(d.Model.Ref) {
				v.warn("No price for %s: its cost shows as $0 and no cost limit applies to it", clean(m))
			}
		}
	}
}
