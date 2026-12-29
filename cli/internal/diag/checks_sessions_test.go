package diag

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// The budget line adds today's (UTC) session spend from the audit's session.open lines; the runs' limit stays theirs.
func TestTheBudgetLineAddsTodaysSessionSpend(t *testing.T) {
	today := "2026-11-13"
	line := func(ts, op, cost string) string {
		return `{"ts":"` + ts + `","id":"x","op":"` + op + `","via":"cli","actor":{"user":"tester"},"args":{"unit":"acme/app","harness":"opencode"` +
			cost + `},"outcome":"ok","ms":5}` + "\n"
	}
	audit := line(today+"T01:00:00.000Z", "session.open", `,"cost_usd":0.25`) +
		line(today+"T02:00:00.000Z", "session.open", `,"cost_usd":"0.17"`) +
		line(today+"T03:00:00.000Z", "session.open", ``) + // not reported
		line(today+"T04:00:00.000Z", "abox.ask_stream", `,"cost_usd":9`) + // not a session
		line("2026-11-12T23:59:59.000Z", "session.open", `,"cost_usd":5`) + // yesterday
		"not json session.open\n"
	cases := []struct {
		name, audit, doc string
		want             Check
	}{
		{"no audit", "", `{"spend_today_usd":0.42,"spend_day":"TODAY","budget_day_usd":15}`,
			ok("budget", "$0.42 of $15.00 spent today (UTC) by runs, $0.00 by sessions")},
		{"sessions", audit, `{"spend_today_usd":0.42,"spend_day":"TODAY","budget_day_usd":15}`,
			ok("budget", "$0.42 of $15.00 spent today (UTC) by runs, $0.42 by sessions")},
		{"no limit", audit, `{"spend_today_usd":1,"budget_day_usd":0}`,
			ok("budget", "$1.00 spent today (UTC) by runs, $0.42 by sessions, with no daily limit")},
		{"sessions past the runs' limit warn of runs only", audit, `{"spend_today_usd":15,"spend_day":"TODAY","budget_day_usd":15}`,
			warn("budget", "$15.00 of $15.00 spent today (UTC) by runs, $0.42 by sessions. The runs' daily limit is reached, so no new run starts until 00:00 UTC (limits.max_cost_per_day_usd)")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newPhase2World(t)
			w.status(strings.ReplaceAll(tc.doc, "TODAY", today))
			if tc.audit != "" {
				w.write(filepath.Join("var", "log", "abox", auditFile), tc.audit, 0o640)
			}
			wantChecks(t, w.checkup((*Doctor).checkBudgets).Checks, tc.want)
		})
	}
}

// With no runs' figure (agentd down, or no status yet), the sessions' spend of the day is shown on its own.
func TestTheBudgetLineShowsTheSessionsSpendWithoutTheRuns(t *testing.T) {
	audit := `{"ts":"2026-11-13T01:00:00.000Z","op":"session.open","args":{"cost_usd":0.25}}` + "\n"
	for name, doc := range map[string]string{"no status": "", "no figure": `{"state":"idle"}`} {
		t.Run(name, func(t *testing.T) {
			w := newPhase2World(t)
			if doc != "" {
				w.status(doc)
			}
			wantChecks(t, w.checkup((*Doctor).checkBudgets).Checks) // no session spent anything: nothing
			w.write(filepath.Join("var", "log", "abox", auditFile), audit, 0o640)
			wantChecks(t, w.checkup((*Doctor).checkBudgets).Checks,
				ok("budget", "$0.25 spent today (UTC) by sessions, with no runs' spend reported by agentd"))
		})
	}
}

// Only the audit's last 4 MiB is read: a session line before them counts nothing.
func TestTheSessionSpendReadsTheAuditsTailOnly(t *testing.T) {
	w := newPhase2World(t)
	old := `{"ts":"2026-11-13T00:00:00.000Z","op":"session.open","args":{"cost_usd":7}}` + "\n"
	pad := strings.Repeat(`{"ts":"2026-11-13T00:00:01.000Z","op":"config.apply","args":{}}`+"\n", auditReadMax/60)
	recent := `{"ts":"2026-11-13T11:00:00.000Z","op":"session.open","args":{"cost_usd":0.5}}` + "\n"
	w.write(filepath.Join("var", "log", "abox", auditFile), old+pad+recent, 0o640)
	if got := w.d.sessionSpendToday(); got != 0.5 {
		t.Errorf("spend %v, want 0.5", got)
	}
}

func TestTheScratchTimersLine(t *testing.T) {
	unit := filepath.Join("etc", "systemd", "system", box.ScratchTimerUnit)
	w := newPhase2World(t)
	wantChecks(t, w.checkup((*Doctor).checkScratch).Checks, warn("scratch cleanup",
		box.ScratchTimerUnit+" is missing, so old files in the person's scratch folders stay. Run sudo abox upgrade to install it again"))

	w = newPhase2World(t)
	w.write(unit, "[Timer]\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkScratch).Checks, ok("scratch cleanup", box.ScratchTimerUnit+" is enabled and active"))

	w = newPhase2World(t)
	w.write(unit, "[Timer]\n", 0o644)
	w.inactive[box.ScratchTimerUnit] = true
	wantChecks(t, w.checkup((*Doctor).checkScratch).Checks, warn("scratch cleanup", box.ScratchTimerUnit+
		" is not enabled and active, so old files in the person's scratch folders stay. Run sudo systemctl enable --now "+box.ScratchTimerUnit+" to start it"))
}
