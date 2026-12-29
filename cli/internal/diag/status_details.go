package diag

import (
	"fmt"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/look"
	"github.com/taseenb/abox/cli/internal/render"
)

// Details is everything status says about the box, line by line, its words as agentd and the files hold them: the
// account, the tree, the manifest, the configuration and its deployed copy, the default model, the units, the cost
// notices, then the daemon's state. `abox status -v` prints it under DETAILS. r names the hints: abox -b BOX VERB through
// a client.
func Details(d *StatusData, r *render.Renderer) string {
	var out strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&out, format, args...) }
	at := d.At

	switch d.Manifest.State {
	case "invalid":
		w("  Installed:  INVALID manifest %s\n", d.Manifest.Path)
		return out.String()
	case "missing":
		w("  Installed:  no (missing %s)\n", d.Manifest.Path)
	}
	if a := d.Account; a != nil {
		home := a.Home
		if home == "" {
			home = "?"
		}
		w("  Account:    %-10s uid %s, home %s\n", a.Name, a.UID, home)
	}
	w("  Tools:      %s\n", d.Tools)
	w("  Manifest:   %s\n", d.Manifest.Path)

	if c := d.Config; c != nil {
		switch c.State {
		case "valid":
			w("  Config:     %s (valid)\n", c.Path)
		case "invalid":
			w("  Config:     %s (INVALID)\n", c.Path)
		default:
			w("  Config:     %s (missing)\n", c.Path)
		}
	}
	if d.Deployed.State == "present" {
		w("  Deployed:   %s\n", d.Deployed.Path)
	} else {
		w("  Deployed:   MISSING\n")
	}

	if m := d.Model; m != nil {
		if m.Ref == "" {
			w("  Model:      not set (%s)\n", r.Hint(true, "model set default <provider/model>"))
		} else {
			w("  Model:      %s (%s)\n", m.Ref, modelKey(m, r))
			for _, note := range m.Notes {
				if strings.Contains(note, "has no price") {
					w("              %s\n", note)
				}
			}
			if m.DaemonProblem != "" {
				w("  Model:      the daemon reports that it cannot use the model (%s). See %s\n", m.DaemonProblem, r.Hint(true, "doctor"))
			}
		}
	}

	if d.Phase < 2 {
		w("\n  Phase:      the foundation only (no runtimes, secrets or units yet)\n")
		w("  Units:      none installed yet\n")
		return out.String()
	}
	w("\n")
	for _, u := range d.Units {
		if u.Idle {
			w("  %-26s %s\n", u.Name, apply.IdleWords)
			continue
		}
		w("  %-26s %-10s %s\n", u.Name, u.State, u.Enabled)
	}
	w("\n")

	for _, c := range d.Costs {
		w("  %-10s%s\n", c.Extension+":", c.Notice)
	}

	var doc *box.StatusDoc
	if len(d.Daemon) > 0 {
		doc, _ = box.ReadStatusDoc(d.Daemon)
	}
	if doc == nil {
		doc = &box.StatusDoc{}
	}
	statusExists := d.StatusFile == "ok" || d.StatusFile == "unreadable"
	updated := doc.UpdatedAt
	heartbeat := doc.Heartbeat
	if heartbeat == "" {
		heartbeat = updated
	}
	state := or(doc.State, "unknown")
	age := func(ts string) string { return render.AgeSince(ts, at) }
	// a waiting run holds no slot and says why; paused runs keep spending.
	printRuns := func(paused bool) {
		for _, run := range doc.Runs {
			thread := withProject(run.Thread, run.Project)
			runID := func() {
				if run.RunID != "" {
					w("  Run:      %s\n", run.RunID)
				}
			}
			if run.Phase == "waiting" {
				line := fmt.Sprintf("  Agentd:   waiting — %s", thread)
				if waiting := run.Waiting; waiting != nil {
					if waiting.Reason != "" {
						line += ": " + waiting.Reason
					}
					if waiting.Since != "" {
						line += " (for " + age(waiting.Since) + ")"
					}
				}
				w("%s\n", line)
				runID()
				continue
			}
			phase := or(run.Phase, "running")
			// its agents' last activity: a message, a tool call or result; none before the first
			activity := ""
			if run.LastActivityAt != "" {
				activity = ", last activity " + age(run.LastActivityAt) + " ago"
			}
			if paused {
				w("  Agentd:   still working, not polled — %s %s for %s%s\n", phase, thread, age(run.StartedAt), activity)
			} else {
				w("  Agentd:   working — %s %s for %s%s (heartbeat %s ago)\n", phase, thread, age(run.StartedAt), activity, age(heartbeat))
			}
			runID()
			if run.SessionID != "" {
				suffix := ""
				if run.Change != "" {
					suffix = " (PR " + box.ShortID(run.Repo, run.Change) + ")"
				}
				w("  Session:  %s%s\n", run.SessionID, suffix)
			}
		}
	}
	paused := d.Paused
	switch {
	case paused && !statusExists:
		w("  Agentd:   STANDBY (%s)\n", d.PausedFile)
	case statusExists:
		switch {
		case paused:
			w("  Agentd:   STANDBY (%s)\n", d.PausedFile)
			printRuns(true)
		case state == "running":
			printRuns(false)
			// A run keeps going while the repo host rejects its credential; its delivery waits.
			if doc.Error != "" {
				w("  Warning:  %s\n", doc.Error)
			}
		case state == "waiting":
			// no provider is bound for a contract agentd needs (repo-host@1): it starts no work until one is
			w("  Agentd:   waiting for %s — starts no work (heartbeat %s ago)\n", or(doc.Waiting, "a provider"), age(heartbeat))
			printRuns(false)
		case state == "idle":
			w("  Agentd:   idle — last poll %s ago\n", age(updated))
		case state == "paused":
			w("  Agentd:   paused (status written %s ago)\n", age(updated))
		case state == "error":
			w("  Agentd:   ERROR — %s (%s ago)\n", or(doc.Error, "unknown"), age(updated))
		default:
			w("  Agentd:   %s (%s ago)\n", state, age(updated))
		}
		if d.StatusProblem != "" {
			w("  Warning:  %s (agentd and abox differ in version? %s)\n", render.Line(d.StatusProblem), r.Hint(true, "doctor"))
		}
		if doc.Reload != nil && doc.Reload.Error != "" {
			w("  Warning:  agentd: %s\n", doc.Reload.Error)
		}
		for _, text := range doc.Warnings {
			if text != "" {
				w("  Warning:  agentd: %s\n", render.Line(text))
			}
		}

		if last := doc.LastOutcome; last != nil {
			line := fmt.Sprintf("%s %s", withProject(last.Thread, last.Project), box.Shown(doc.Words(last.Source), or(last.Outcome, "?")))
			if last.Reason != "" {
				line += " — " + last.Reason
			}
			w("  Last run: %s (%s ago)\n", line, age(last.At))
		}
		if len(doc.Queue) > 0 {
			names := make([]string, 0, len(doc.Queue))
			for _, entry := range doc.Queue {
				names = append(names, withProject(entry.Thread, entry.Project))
			}
			w("  Queue:    %d waiting: %s\n", len(doc.Queue), strings.Join(names, ", "))
		}
		holding := doc.Holding()
		if doc.Capacity != nil {
			w("  Parallel: %s\n", capacityLine(doc.Capacity, len(holding)))
		}
		if paused {
			spendLine(w, doc, at, holding)
			break
		}

		if limitedUntil := doc.RateLimitedUntil; limitedUntil != "" {
			if until, ok := render.ParseTimestamp(limitedUntil); ok && until.After(at) {
				extra := ""
				if doc.RateLimitScope != "" {
					extra = ", " + doc.RateLimitScope
				}
				w("  %s rate limited, so discovery is paused until %s (attempt %s%s)\n",
					statusLabel(statusHost(doc)), limitedUntil, or(doc.RateLimitAttempts.String(), "?"), extra)
			}
		}
		for _, line := range sourceSections(doc, r) {
			w("%s\n", line)
		}
		for _, line := range sourceLines(doc) {
			w("%s\n", line)
		}
		if server := doc.Server; server.URL != "" {
			w("  Server:   %s\n", serverLine(d.harness(), server))
		}
		if m := doc.Models; m != nil {
			roles := []string{or(m.Triage, "?"), or(m.Lead, "?"), or(m.Builder, "?"), or(m.Reviewer, "?")}
			if roles[0] == roles[1] && roles[1] == roles[2] && roles[2] == roles[3] {
				w("  Model:    %s\n", roles[0])
			} else {
				w("  Models:   %s %s, %s %s, %s %s, %s %s\n", look.RoleName("triage"), roles[0], look.RoleName("lead"), roles[1],
					look.RoleName("builder"), roles[2], look.RoleName("reviewer"), roles[3])
			}
		}
		spendLine(w, doc, at, holding)
		if n := len(doc.UnpricedModels); n > 0 {
			its, it := "its", "it"
			if n > 1 {
				its, it = "their", "them"
			}
			w("  Unpriced: %s: %s cost shows as $0 and no cost limit applies to %s\n", strings.Join(doc.UnpricedModels, ", "), its, it)
		}
		if heartbeat != "" && state != "paused" {
			if hb, ok := render.ParseTimestamp(heartbeat); ok {
				if seconds := at.Unix() - hb.Unix(); seconds > 120 {
					w("  Warning:  the status heartbeat is stale (%s). Check abox-agentd.service\n", render.Age(seconds))
				}
			}
		}
	case d.StatusFile == "needs-root":
		w("  Agentd:   run state needs root: %s\n", r.Hint(true, "status"))
	default:
		w("  Agentd:   no status yet\n")
	}
	if r := d.RestartOwed; r != nil {
		var names []string
		for _, u := range r.Units {
			names = append(names, u.Name)
		}
		w("  Restart:  %s; new runs wait\n", apply.RestartOwedLine(names, r.Runs))
		for _, u := range r.Units {
			line := u.Name
			if u.Reason != "" {
				line += ": " + u.Reason
			}
			if u.At != "" {
				line += " (" + age(u.At) + " ago)"
			}
			w("            %s\n", line)
		}
	}
	return out.String()
}

// spendLine: a waiting run spends nothing; an older status file lacks some fields.
func spendLine(w func(string, ...any), doc *box.StatusDoc, at time.Time, holding []box.RunStatus) {
	spent := doc.SpendToday(at.UTC().Format("2006-01-02"))
	if spent == "" {
		return
	}
	line := "today " + render.USDVsLimit(spent, or(doc.BudgetDayUSD.String(), "0"))
	if len(holding) == 1 {
		if cost := holding[0].CostUSD.String(); cost != "" {
			line += "; this run " + render.USDVsLimit(cost, or(doc.BudgetRunUSD.String(), "0"))
		}
	} else if len(holding) > 1 {
		line += fmt.Sprintf("; %d runs in flight", len(holding))
	}
	w("  Spend:    %s\n", line)
}

// sourceLines: agentd's event sources and repo host, each with its state and, while its credential is refused, the hint.
func sourceLines(doc *box.StatusDoc) []string {
	var out []string
	if len(doc.Sources) > 0 {
		names := sortedKeys(doc.Sources)
		parts := make([]string, 0, len(names))
		for _, name := range names {
			source := doc.Sources[name]
			part := name + " " + or(source.State, "?")
			if source.Error != "" {
				part += " (" + render.Line(source.Error) + ")"
			}
			parts = append(parts, part)
		}
		out = append(out, "  Sources:  "+strings.Join(parts, ", "))
	}
	if host := doc.RepoHost; host != nil {
		line := "  Repo host: " + or(host.Name, "?")
		if host.Auth != "" {
			line += " (" + host.Auth + ")"
		}
		out = append(out, line+" "+or(host.State, "?"))
	}
	return out
}

func capacityLine(c *box.CapacityStatus, inUse int) string {
	slots := or(c.Slots.String(), "1")
	if c.Problem != "" {
		return fmt.Sprintf("%d of %s in use (one job at a time: %s)", inUse, slots, c.Problem)
	}
	limited := or(c.LimitedBy, "?")
	if override := c.Override.String(); override != "" && override != "0" {
		return fmt.Sprintf("%d of %s in use (set by limits.max_parallel_runs, while the box's %s allows %s)", inUse, slots, limited, or(c.Computed.String(), "?"))
	}
	line := fmt.Sprintf("%d of %s in use (limited by %s)", inUse, slots, limited)
	if r := c.HeadroomRefusal; r != nil {
		line += fmt.Sprintf(". The box was short of %s at %s", or(r.Reason, "?"), or(r.At, "?"))
	}
	return line
}

// sourceSections: "NAME: acting as LOGIN (AUTH)" per source, then each repository it cannot serve, in name order.
func sourceSections(doc *box.StatusDoc, r *render.Renderer) []string {
	var out []string
	for _, name := range sortedKeys(doc.Sources) {
		source := doc.Sources[name]
		if source.Login == "" {
			continue
		}
		line := statusLabel(name) + " acting as " + render.Line(source.Login)
		if source.Auth != "" {
			line += " (" + render.Line(source.Auth) + ")"
		}
		out = append(out, "  "+line)
		for _, slug := range sortedKeys(source.Repos) {
			out = append(out, fmt.Sprintf("  %s %s is not served (%s). Run %s to see why", statusLabel(name), render.Line(slug), render.Line(source.Repos[slug]), r.Hint(true, "ext status "+name)))
		}
	}
	return out
}

// statusLabel: "NAME:" padded as "Sources:" is.
func statusLabel(name string) string { return fmt.Sprintf("%-9s", render.Line(name)+":") }

// withProject: a thread ("?" for none) with a project run's project after it (o/r#1 (shop)).
func withProject(thread, project string) string {
	if project == "" {
		return or(thread, "?")
	}
	return or(thread, "?") + " (" + render.Line(project) + ")"
}

// plural is noun for one, else noun with an s (the web's plural()); n is a count as status.json holds it.
func plural(n, noun string) string {
	if n == "1" {
		return noun
	}
	return noun + "s"
}
