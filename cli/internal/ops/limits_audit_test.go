package ops

import (
	"encoding/json"
	"testing"
)

// The audit line keeps any other text as "…"; an id-shaped word is at most 16 bytes.
func TestTheLimitsAuditKeepsOnlyNumbersNullAndWords(t *testing.T) {
	t.Parallel()
	values := map[string]json.RawMessage{
		"max_fix_loops":        json.RawMessage(`3`),
		"max_cost_per_run_usd": json.RawMessage(`2.5e1`),
		"max_parallel_runs":    json.RawMessage(`"auto"`),
		"max_builders_per_run": json.RawMessage(`null`),
		"max_cost_per_day_usd": json.RawMessage(`"a b"`),
		"trail_retention_days": json.RawMessage(`[1]`),
		"trail_max_mb":         json.RawMessage(`"X"`),
	}
	got := limitsAudit(LimitsSetArgs{Values: values, Step: StepPlan})
	want := `max_builders_per_run=null,max_cost_per_day_usd=…,max_cost_per_run_usd=2.5e1,max_fix_loops=3,` +
		`max_parallel_runs="auto",trail_max_mb=…,trail_retention_days=…`
	if got["limits"] != want || got["step"] != StepPlan {
		t.Errorf("got %v\nwant %s", got, want)
	}
	long := limitsAudit(LimitsSetArgs{Values: map[string]json.RawMessage{"max_fix_loops": json.RawMessage(`"abcdefghijklmnopq"`)}})
	if long["limits"] != "max_fix_loops=…" {
		t.Errorf("a word past 16 bytes: %v", long)
	}
}
