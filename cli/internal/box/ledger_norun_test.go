package box

import (
	"reflect"
	"testing"
)

// The explorer's and the interpreter's lines are no run's stages: no row in `abox history`, no detail, and a
// run's outcome and duration as without them.
func TestExplorerAndInterpreterLinesAreNoRun(t *testing.T) {
	ledger := []byte(`{"ts":"2020-01-01T01:00:00Z","run_id":"p","source":"github","thread":"o/r#1","repo":"o/r","stage":"run_started"}
{"ts":"2020-01-01T01:05:00Z","run_id":"p","source":"github","thread":"o/r#1","repo":"o/r","stage":"run_finished","outcome":"delivered","cost_total_usd":0.5}
{"ts":"2020-01-01T01:09:00Z","run_id":"p","source":"github","thread":"o/r#1","repo":"o/r","stage":"interpret","via":"source","intent":"steer","model":"m","cost_usd":0.01,"ok":true}
{"ts":"2020-01-01T01:10:00Z","run_id":"","source":"github","thread":"o/r#2","repo":"","stage":"interpret","via":"source","intent":"question","model":"m","cost_usd":0.01,"ok":true}
{"ts":"2020-01-01T01:11:00Z","run_id":"","source":"github","thread":"o/r#3","repo":"","stage":"interpret","via":"cli","ok":false,"why":"not json"}
{"ts":"2020-01-01T01:12:00Z","run_id":"e1","source":"github","thread":"o/r#2","repo":"o/r","stage":"explore_started","model":"m","session":"ses_1"}
{"ts":"2020-01-01T01:13:00Z","run_id":"e1","source":"github","thread":"o/r#2","repo":"o/r","stage":"explore_finished","outcome":"answered"}
{"ts":"2020-01-01T01:14:00Z","run_id":"e2","source":"github","thread":"o/r#4","repo":"o/r","stage":"explore_started","model":"m","session":"ses_2"}
`)
	runs := Summarize(ledger, "", ledgerNow)
	if len(runs) != 1 || runs[0].RunID != "p" || runs[0].Outcome == "running" {
		t.Fatalf("%+v", runs)
	}
	alone := Summarize(ledger[:indexOfLine(ledger, 2)], "", ledgerNow)
	if !reflect.DeepEqual(runs, alone) || runs[0].DurationS != 300 {
		t.Fatalf("an interpret line moved the run: %+v, without it %+v", runs[0], alone[0])
	}
	for _, id := range []string{"", "e1", "e2"} {
		if d, ok := DetailOf(ledger, id, ledgerNow); ok {
			t.Fatalf("a detail for %q: %+v", id, d)
		}
	}
	if d, ok := DetailOf(ledger, "p", ledgerNow); !ok || len(d.Stages) != 2 || d.Run.DurationS != 300 {
		t.Fatalf("%+v %v", d, ok)
	}
}

// A line with no run id (a steer kept on a task with no run) is no run, so `abox history` does not list it.
func TestALineWithNoRunIDIsNoRun(t *testing.T) {
	ledger := []byte(`{"ts":"2020-01-01T01:00:00Z","run_id":"p","source":"github","thread":"o/r#1","repo":"o/r","stage":"run_started"}
{"ts":"2020-01-01T01:05:00Z","run_id":"p","source":"github","thread":"o/r#1","repo":"o/r","stage":"run_finished","outcome":"delivered","cost_total_usd":0.5}
{"ts":"2020-01-01T01:20:00Z","run_id":"q","source":"github","thread":"o/r#5","repo":"o/r","stage":"run_started"}
{"ts":"2020-01-01T01:30:00Z","run_id":"","source":"github","thread":"o/r#2","repo":"o/r","stage":"steer","steers":"queued","comments":[{"id":7,"source":"thread","author":"a"}]}
`)
	runs := Summarize(ledger, "", ledgerNow)
	without := append(append([]byte{}, ledger[:indexOfLine(ledger, 3)]...), ledger[indexOfLine(ledger, 4):]...)
	if alone := Summarize(without, "", ledgerNow); len(runs) != 2 || !reflect.DeepEqual(runs, alone) {
		t.Fatalf("the steer line with no run id moved the runs: %+v, without it %+v", runs, alone)
	}
	if runs[0].RunID != "p" || runs[0].Outcome == "running" || runs[1].RunID != "q" || runs[1].Outcome != "running" {
		t.Fatalf("%+v", runs)
	}
	if d, ok := DetailOf(ledger, "", ledgerNow); ok {
		t.Fatalf("a detail for no run id: %+v", d)
	}
}

// indexOfLine is the offset where the ledger's line n (0-based) starts.
func indexOfLine(ledger []byte, n int) int {
	at := 0
	for i := 0; i < n; i++ {
		for ledger[at] != '\n' {
			at++
		}
		at++
	}
	return at
}
