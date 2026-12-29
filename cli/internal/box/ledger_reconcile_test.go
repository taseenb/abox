package box

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// agentd's reconcile run id and its stages that are no run are the runner's (cli/testdata/ledger-ids.json, read by
// runner/test/ledger-ids.test.ts too).
func TestTheReconcileRunIDIsAgentds(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "ledger-ids.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ids struct {
		Reconcile   string   `json:"reconcile"`
		NoRunStages []string `json:"no_run_stages"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ids); err != nil {
		t.Fatal(err)
	}
	if ids.Reconcile != ReconcileRunID {
		t.Fatalf("ledger-ids.json holds reconcile = %q, want %q", ids.Reconcile, ReconcileRunID)
	}
	held := map[string]bool{}
	for _, stage := range ids.NoRunStages {
		held[stage] = true
	}
	if len(held) != len(ids.NoRunStages) || len(held) != len(noRunStages) {
		t.Fatalf("ledger-ids.json holds no_run_stages %v, the reader %v", ids.NoRunStages, noRunStages)
	}
	for stage := range noRunStages {
		if !held[stage] {
			t.Fatalf("ledger-ids.json lacks %q (the reader's %v)", stage, noRunStages)
		}
	}
}

// A change that ended between runs is agentd's reconcile line: no run of the box, in the list or in a run's detail.
func TestAReconcileLineIsNoRun(t *testing.T) {
	ledger := []byte(`{"ts":"2020-01-01T01:00:00Z","run_id":"p","source":"github","thread":"o/r#1","repo":"o/r","stage":"run_started"}
{"ts":"2020-01-01T01:05:00Z","run_id":"p","source":"github","thread":"o/r#1","repo":"o/r","stage":"blocked","reason":"no tests"}
{"ts":"2020-01-01T00:30:00Z","run_id":"reconcile","source":"github","thread":"o/r#2","repo":"o/r","stage":"change_ended","status":"merged","change":"o/r#3"}
{"ts":"2020-01-01T02:00:00Z","run_id":"reconcile","source":"github","thread":"o/r#1","repo":"o/r","stage":"change_ended","status":"closed","change":"o/r#4"}
`)
	runs := Summarize(ledger, "", ledgerNow)
	if len(runs) != 1 || runs[0].RunID != "p" || runs[0].Outcome != "blocked" {
		t.Fatalf("%+v", runs)
	}
	if got := Summarize(ledger, "o/r", ledgerNow); len(got) != 1 || got[0].RunID != "p" {
		t.Fatalf("--repo: %+v", got)
	}
	if d, ok := DetailOf(ledger, ReconcileRunID, ledgerNow); ok {
		t.Fatalf("a reconcile detail: %+v", d)
	}
	if d, ok := DetailOf(ledger, "p", ledgerNow); !ok || len(d.Stages) != 2 {
		t.Fatalf("%+v %v", d, ok)
	}
}
