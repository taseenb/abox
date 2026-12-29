package box

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDetailOfARun(t *testing.T) {
	ledger := strings.Join([]string{
		`{"run_id":"r1","ts":"2026-11-17T10:00:00.000Z","stage":"run_started","source":"github","thread":"o/r#5","repo":"o/r","title":"x"}`,
		`{"run_id":"r2","ts":"2026-11-17T10:00:01.000Z","stage":"run_started","source":"github","thread":"o/s#1","repo":"o/s"}`,
		`{"run_id":"r1","ts":"2026-11-17T10:01:00.000Z","stage":"triage","verdict":"build\nmore"}`,
		`{"run_id":"r1","ts":"2026-11-17T10:02:00.000Z","stage":"step","step":"tests","phase":"start"}`,
		`{"run_id":"r1","ts":"2026-11-17T10:03:00.000Z","stage":"step","step":"tests","phase":"end","ms":60000,"outcome":"ok"}`,
		`{"run_id":"r1","ts":"2026-11-17T10:03:01.000Z","stage":"step","step":"push","phase":"end","outcome":"skipped"}`,
		`{"run_id":"r1","ts":"2026-11-17T10:03:30.000Z","stage":"control","verb":"stop","via":"cli","answer":"accepted","why":"The run was stopped."}`,
		`{"run_id":"r1","ts":"2026-11-17T10:04:00.000Z","stage":"run_finished","change":"o/r#34","cost_total_usd":0.42,` +
			`"sessions":[{"id":"ses_a","agent":"lead","model":"p/m","cost_usd":0.4,"tokens":{"input":10,"output":2},"started_at":"2026-11-17T10:00:00Z"},` +
			`{"id":"ses_b","agent":"builder\u001b[31m","parent":"ses_a","model":"p/m2","unpriced":true},{"agent":"no id"}]}`,
		`not json`,
	}, "\n")
	d, ok := DetailOf([]byte(ledger), "r1", time.Date(2026, 11, 17, 11, 0, 0, 0, time.UTC))
	if !ok {
		t.Fatal("r1 not found")
	}
	if d.Run.RunID != "r1" || d.Run.Outcome != "finished" || d.Run.Change == nil || *d.Run.Change != "o/r#34" || d.Run.DurationS != 240 {
		t.Errorf("summary: %+v", d.Run)
	}
	stages := []string{}
	for _, s := range d.Stages {
		stages = append(stages, s.Stage+"|"+s.Detail)
	}
	if got := strings.Join(stages, ","); got != "run_started|,triage|build,run_finished|PR #34" {
		t.Errorf("stages %s", got)
	}
	if len(d.Steps) != 2 || d.Steps[0].Step != "tests" || d.Steps[0].Started == "" || *d.Steps[0].MS != 60000 || d.Steps[0].Outcome != "ok" ||
		d.Steps[1].Step != "push" || d.Steps[1].Started != "" || d.Steps[1].Outcome != "skipped" || d.Steps[1].MS != nil {
		t.Errorf("steps %+v", d.Steps)
	}
	if len(d.Sessions) != 2 || d.Sessions[0].Tokens == nil || d.Sessions[0].Tokens.Input != 10 || d.Sessions[0].CostUSD.String() != "0.4" ||
		d.Sessions[1].Agent != "builder?[31m" || !d.Sessions[1].Unpriced || d.Sessions[1].CostUSD != nil {
		t.Errorf("sessions %+v", d.Sessions)
	}
	if _, err := json.Marshal(d); err != nil {
		t.Fatal(err)
	}
	if _, ok := DetailOf([]byte(ledger), "nope", time.Now()); ok {
		t.Error("an unknown run was found")
	}
}

// A blocked line's class and steps are the detail's, a step a line; a line from before has none, and a
// stop after the block clears them.
func TestDetailOfABlockedRunHasItsClassAndSteps(t *testing.T) {
	start := `{"run_id":"20261117100000000-0123abcd","ts":"2026-11-17T10:00:00.000Z","stage":"run_started","source":"github","thread":"o/r#5","repo":"o/r"}`
	blocked := `{"run_id":"20261117100000000-0123abcd","ts":"2026-11-17T10:05:00.000Z","stage":"blocked","reason":"push refused\nmore",` +
		`"class":"push","recover":"The box could not push the branch.\n\n  Run sudo abox doctor.\nComment /abox once it is fixed.\u001b[31m"}`
	d, ok := DetailOf([]byte(start+"\n"+blocked), "20261117100000000-0123abcd", time.Now())
	if !ok || d.Class != "push" || strings.Join(d.Recover, "|") != "The box could not push the branch.|  Run sudo abox doctor.|Comment /abox once it is fixed.?[31m" {
		t.Errorf("class %q recover %q", d.Class, d.Recover)
	}
	old := `{"run_id":"20261117100000000-0123abcd","ts":"2026-11-17T10:05:00.000Z","stage":"blocked","reason":"x","class":"Not A Class"}`
	stop := `{"run_id":"20261117100000000-0123abcd","ts":"2026-11-17T10:06:00.000Z","stage":"cancelled","reason":"stopped"}`
	for _, ledger := range []string{start + "\n" + old, start + "\n" + blocked + "\n" + stop} {
		if d, _ := DetailOf([]byte(ledger), "20261117100000000-0123abcd", time.Now()); d.Class != "" || d.Recover != nil {
			t.Errorf("%s: class %q recover %q", ledger, d.Class, d.Recover)
		}
	}
	data, _ := json.Marshal(RunDetail{})
	if strings.Contains(string(data), "class") || strings.Contains(string(data), "recover") {
		t.Errorf("an unblocked run's detail: %s", data)
	}
}

func TestRunIDsOf(t *testing.T) {
	ledger := strings.Join([]string{
		`{"run_id":"20261117100000000-0123abcd","ts":"2026-11-17T10:00:00.000Z","stage":"run_started"}`,
		`{"run_id":"20261117110000000-4567ef01","ts":"2026-11-17T11:00:00.000Z","stage":"run_started"}`,
		`{"run_id":"20261117100000000-0123abcd","ts":"2026-11-17T10:05:00.000Z","stage":"blocked","reason":"-4567ef01"}`,
		`not json -0123abcd`,
	}, "\n")
	if got := strings.Join(RunIDsOf([]byte(ledger), ""), ","); got != "20261117100000000-0123abcd,20261117110000000-4567ef01" {
		t.Errorf("all: %s", got)
	}
	if got := strings.Join(RunIDsOf([]byte(ledger), "-4567ef01"), ","); got != "20261117110000000-4567ef01" {
		t.Errorf("a suffix: %s", got)
	}
}

func TestDetailOfARunThatHandedOffNumbersItsLeads(t *testing.T) {
	line := func(rest string) string {
		return `{"run_id":"r1","ts":"2026-11-17T10:00:00.000Z","source":"github","thread":"o/r#5","repo":"o/r",` + rest + `}`
	}
	ledger := strings.Join([]string{line(`"stage":"run_started"`), line(`"stage":"rotated","number":5,"checks":"pass"`), line(`"stage":"rotated","number":6,"checks":"fail"`),
		line(`"stage":"run_finished","sessions":[{"id":"t","agent":"triage"},{"id":"a","agent":"lead"},{"id":"b","agent":"builder","parent":"a"},{"id":"c","agent":"lead"},{"id":"d","agent":"lead"}]`)}, "\n")
	d, _ := DetailOf([]byte(ledger), "r1", time.Now())
	names := []string{}
	for _, s := range d.Sessions {
		names = append(names, s.Name())
	}
	if got := strings.Join(names, "|"); got != "triage|lead, session 4|builder|lead, session 5|lead, session 6" {
		t.Errorf("the sessions' names: %s", got)
	}
	if s := d.Stages[2]; Shown(NeutralWords, s.Stage)+" "+s.Detail != "handed off to session 6 (checks: fail)" {
		t.Errorf("the handoff's words: %+v", s)
	}
	plain, _ := DetailOf([]byte(line(`"stage":"run_finished","sessions":[{"id":"a","agent":"lead"}]`)), "r1", time.Now())
	if plain.Sessions[0].Name() != "lead" {
		t.Errorf("a run with one lead: %s", plain.Sessions[0].Name())
	}
}

func TestDetailOfNamesTheFilesToLookAtFirst(t *testing.T) {
	line := func(rest string) string {
		return `{"run_id":"r1","ts":"2026-12-27T10:00:00.000Z","source":"s","thread":"o/r#5","repo":"o/r",` + rest + `}`
	}
	held, _ := DetailOf([]byte(line(`"stage":"run_started"`)+"\n"+line(`"stage":"paused","reason":"push","guarded":["ci/a.yml",7,"ci/\u001bb.yml"],"guarded_more":2`)), "r1", time.Now())
	if got := strings.Join(held.Guarded.Lines(), "|"); got != "ci/a.yml|ci/?b.yml|and 2 more" || held.GuardedWords() != "waiting for approval" || held.HighRisk != nil {
		t.Errorf("a held run: %q %q %v", got, held.GuardedWords(), held.HighRisk)
	}
	if held.Run.ReasonWords() != PushWords || *held.Run.Reason != "push" || held.Stages[1].Detail != PushWords {
		t.Errorf("its reason: %q, stage %+v", held.Run.ReasonWords(), held.Stages[1])
	}
	pushed, _ := DetailOf([]byte(line(`"stage":"run_started","approves":"r0"`)+"\n"+line(`"stage":"delivery","guarded":["ci/a.yml"],"high_risk":["go.mod"],"approved_by":"alice"`)), "r1", time.Now())
	if pushed.Approves != "r0" || pushed.GuardedWords() != "approved by alice" || strings.Join(pushed.HighRisk.Lines(), "|") != "go.mod" {
		t.Errorf("an approved run: %+v", pushed)
	}
	old, _ := DetailOf([]byte(line(`"stage":"delivery","high_risk":[]`)+"\n"+line(`"stage":"paused","reason":"budget","guarded":["no"]`)), "r1", time.Now())
	if data, _ := json.Marshal(old); old.Guarded != nil || old.HighRisk != nil || strings.Contains(string(data), "guarded") {
		t.Errorf("a run with none: %s", data)
	}
}
