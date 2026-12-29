package ops

import (
	"cmp"
	"context"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/diag"
	"github.com/taseenb/abox/cli/internal/session"
)

// harness.status: `abox harness status` and the web's Harnesses tab. diag.HarnessFacts, then what diag
// cannot read: the sessions open, the runs that ended today and today's spend (the ledger, the audit), and with Checks
// the doctor's rows about each harness that are not ok. It only reads: no harness is asked, an idle one stays idle.

func init() {
	// the doctor's time with Checks (doctor.report's), else a second
	register(&Op{Name: "harness.status", Root: true, Timeout: 3 * time.Minute, Decode: strict[HarnessStatusArgs],
		Run: typed(harnessStatus)})
}

// HarnessStatusArgs: ID keeps that harness ("": every installed one); Checks adds the doctor's rows.
type HarnessStatusArgs struct {
	ID     string `json:"id,omitempty"`
	Checks bool   `json:"checks,omitempty"`
}

func harnessStatus(ctx context.Context, d Deps, a HarnessStatusArgs) (*diag.HarnessStatus, error) {
	if a.ID != "" && !box.IsHarness(a.ID) {
		return nil, Refused("%q is not a harness id", a.ID)
	}
	e := d.env()
	root := e.IsRoot == nil || e.IsRoot()
	st := diag.HarnessFacts(ctx, e.Session, d.P, root, a.ID)
	if a.ID != "" && len(st.Harnesses) == 0 {
		return nil, NotInstalled(a.ID)
	}
	now := d.S.Now().UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	ledger, _ := readLedgerSince(d, midnight) // none read: no run ended today
	runs := box.SummarizeOf(ledger, box.RunFilter{}, now)
	var checks []diag.Check
	st.Checked = a.Checks
	if a.Checks {
		report, err := doctorReport(ctx, d, NoArgs{})
		if err != nil {
			return nil, err
		}
		checks = report.Checks
	}
	for i := range st.Harnesses {
		h := &st.Harnesses[i]
		h.Sessions = session.Open(ctx, e.Session.Runner, h.ID)
		for _, r := range runs {
			// a run in flight (running, waiting) is status.json's: HarnessFacts counted it
			if cmp.Or(r.Harness, st.Default) != h.ID || r.Outcome == "running" || r.Outcome == "waiting" || !endedSince(r, midnight) {
				continue
			}
			h.Runs.EndedToday++
			if r.CostUSD != nil {
				if v, err := r.CostUSD.Float64(); err == nil {
					h.Runs.SpendToday += v
				}
			}
		}
		h.Runs.SpendToday += diag.SessionSpendToday(e.Session.FS, d.P.LogDir, now, func(harness string) bool {
			return cmp.Or(harness, st.Default) == h.ID
		})
		for _, c := range checks {
			if c.Harness == h.ID && c.Status != diag.StatusOK {
				h.Checks = append(h.Checks, c)
			}
		}
	}
	return st, nil
}

// endedSince: run r ended at or after t (its start and duration; a start that does not parse ends nothing).
func endedSince(r box.RunSummary, t time.Time) bool {
	started, err := time.Parse(time.RFC3339Nano, r.Started)
	if err != nil {
		return false
	}
	return !started.Add(time.Duration(r.DurationS) * time.Second).Before(t)
}
