package box

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var ledgerNow = time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)

// Summarize: the runs of a ledger, those of repo only when it is set (SummarizeOf with a repository's filter).
func Summarize(ledger []byte, repo string, now time.Time) []RunSummary {
	return SummarizeOf(ledger, RunFilter{Repo: repo}, now)
}

func one(t *testing.T, lines ...string) RunSummary {
	t.Helper()
	runs := Summarize([]byte(strings.Join(lines, "\n")+"\n"), "", ledgerNow)
	if len(runs) != 1 {
		t.Fatalf("%d runs from %q", len(runs), lines)
	}
	return runs[0]
}

func TestOnlyControlCharactersBecomeQuestionMarks(t *testing.T) {
	var in, want strings.Builder
	for c := rune(0); c <= 0xa0; c++ {
		in.WriteRune(c)
		if c <= 0x08 || (c >= 0x0b && c <= 0x1f) || (c >= 0x7f && c <= 0x9f) {
			want.WriteRune('?')
		} else {
			want.WriteRune(c)
		}
	}
	author, _ := json.Marshal(in.String())
	r := one(t, `{"ts":"2020-01-01T00:00:00Z","run_id":"a","stage":"run_started","trigger":{"author":`+string(author)+`}}`)
	if got := r.Trigger.(string); got != want.String() {
		t.Fatalf("%q", got)
	}
}

func TestAnAdminRetryNamesItsFace(t *testing.T) {
	for _, c := range []struct{ trigger, want string }{
		{`{"kind":"admin","via":"web","author":""}`, "admin (via web)"},
		{`{"kind":"admin","via":"cli","author":""}`, "admin (via cli)"},
		{`{"kind":"admin","author":""}`, "admin"},
		{`{"kind":"admin","via":"elsewhere"}`, "admin"},
	} {
		r := one(t, `{"ts":"2020-01-01T00:00:00Z","run_id":"a","stage":"run_started","trigger":`+c.trigger+`}`)
		if got, _ := r.Trigger.(string); got != c.want {
			t.Errorf("%s: %v, want %q", c.trigger, r.Trigger, c.want)
		}
	}
}

func TestTheFieldsRules(t *testing.T) {
	r := one(t,
		`{"ts":"2020-01-01T00:00:00Z","run_id":"a","source":"github","thread":"o/a#2","repo":"o/a","stage":"blocked","reason":"","review_rounds":1.5}`,
		`{"ts":"2020-01-01T00:00:05Z","run_id":"a","stage":"x","review_rounds":-2,"last_review_verdict":"123456789012345678901234","review_limit":"ok","change":7}`,
	)
	if r.Reason != nil || r.ReviewRounds != nil || r.Change != nil || *r.LastReviewVerdict != "12345678901234567890" || *r.ReviewLimit != "ok" || r.Outcome != "blocked" || r.DurationS != 5 {
		t.Fatalf("%+v", r)
	}
	if r.Trigger != nil || r.Kind != "run" || r.Started != "2020-01-01T00:00:00Z" {
		t.Fatalf("no run_started: %+v", r)
	}
	// a reason's first line, cut at 160 code points; a verdict that is false reads as finished
	long := strings.Repeat("é", 200)
	r = one(t, `{"ts":"2020-01-01T00:00:00Z","run_id":"a","stage":"blocked","reason":"\n`+long+`"}`)
	if r.Reason == nil || *r.Reason != "" {
		t.Fatalf("a reason that starts with a line break: %v", r.Reason)
	}
	r = one(t, `{"ts":"2020-01-01T00:00:00Z","run_id":"a","stage":"blocked","reason":"`+long+`\nmore"}`)
	if r.Reason == nil || *r.Reason != strings.Repeat("é", 160) {
		t.Fatalf("%v", r.Reason)
	}
	r = one(t, `{"ts":"2020-01-01T00:00:00Z","run_id":"a","stage":"run_finished","verdict":false}`)
	if r.Outcome != "finished" {
		t.Fatalf("%v", r.Outcome)
	}
	r = one(t, `{"ts":"2020-01-01T00:00:00Z","run_id":"a","stage":"run_started","trigger":"bob","correction":"true"}`)
	if r.Trigger != nil || r.Kind != "run" {
		t.Fatalf("%+v", r)
	}
	// the clock going backwards is 0, a run in flight runs until now
	r = one(t, `{"ts":"2030-01-01T00:00:00Z","run_id":"a","stage":"run_started"}`)
	if r.DurationS != 0 || r.Outcome != "running" {
		t.Fatalf("%+v", r)
	}
}

func TestLinesThatAreNotOneUsableEventAreSkipped(t *testing.T) {
	good := `{"ts":"2020-01-01T00:00:00Z","run_id":"a","stage":"run_started"}`
	for _, bad := range []string{
		`{"ts":"2020-01-01T00:00:00Z","run_id":"b","stage":"run_started"} {"x":1}`,
		`{"ts":"2020-01-01T00:00:00","run_id":"b"}`,
		`{"ts":"2020-01-01 00:00:00Z","run_id":"b"}`,
		`{"ts":1,"run_id":"b"}`,
		`{"ts":"2020-01-01T00:00:00Z","run_id":null}`,
		`"a string"`, `[{"run_id":"b"}]`, `{"ts":"2020-01-01T00:00:00Z","run_id":"b"`, ``,
	} {
		runs := Summarize([]byte(good+"\n"+bad+"\n"), "", ledgerNow)
		if len(runs) != 1 || runs[0].RunID != "a" {
			t.Errorf("%q: %+v", bad, runs)
		}
	}
}

func TestRunsAreOrderedFilteredAndCounted(t *testing.T) {
	ledger := strings.Join([]string{
		`{"ts":"2020-01-01T03:00:00Z","run_id":"c","repo":"o/x","stage":"run_started"}`,
		`{"ts":"2020-01-01T01:00:00Z","run_id":"b","repo":"o/y","stage":"run_started"}`,
		`{"ts":"2020-01-01T01:00:00Z","run_id":"a","repo":"o/x","stage":"run_started"}`,
		`{"ts":"2020-01-01T02:00:00Z","run_id":"d","repo":7,"stage":"run_started"}`,
	}, "\n")
	ids := func(runs []RunSummary) string {
		var s []string
		for _, r := range runs {
			s = append(s, r.RunID)
		}
		return strings.Join(s, ",")
	}
	if got := ids(Summarize([]byte(ledger), "", ledgerNow)); got != "a,b,d,c" { // by start, a tie by run id
		t.Fatalf("%s", got)
	}
	if got := ids(Summarize([]byte(ledger), "o/x", ledgerNow)); got != "a,c" {
		t.Fatalf("%s", got)
	}
}

func TestAWaitingRunSaysWhyUntilItStarts(t *testing.T) {
	lines := []string{
		`{"ts":"2020-01-01T00:00:00Z","run_id":"w","source":"github","thread":"o/r#2","repo":"o/r","stage":"run_started"}`,
		`{"ts":"2020-01-01T00:01:00Z","run_id":"w","stage":"scheduled","decision":"wait","reason":"run #1 is changing ` + "`src/api`" + `"}`,
		`{"ts":"2020-01-01T00:01:00Z","run_id":"w","stage":"build_waiting","reason":"run #1 is changing ` + "`src/api`" + `","blocker":1}`,
	}
	runs := Summarize([]byte(strings.Join(lines, "\n")+"\n"), "", ledgerNow)
	if len(runs) != 1 || runs[0].Outcome != "waiting" || runs[0].Reason == nil || *runs[0].Reason != "run #1 is changing `src/api`" {
		t.Fatalf("waiting: %+v", runs)
	}
	if want := ledgerNow.Unix() - time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).Unix(); runs[0].DurationS != want {
		t.Errorf("a waiting run lasts until now: %d, want %d", runs[0].DurationS, want)
	}
	started := append(lines, `{"ts":"2020-01-01T00:09:00Z","run_id":"w","stage":"build_started"}`)
	runs = Summarize([]byte(strings.Join(started, "\n")+"\n"), "", ledgerNow)
	if runs[0].Outcome != "running" || runs[0].Reason != nil {
		t.Errorf("started: %+v", runs[0])
	}
}

// A control call's line is no stage of the run: a run retried a day later keeps its own duration.
func TestAControlCallIsNoStageOfTheRun(t *testing.T) {
	r := one(t,
		`{"ts":"2020-01-01T00:00:00Z","run_id":"b","source":"github","thread":"o/r#2","repo":"o/r","stage":"run_started"}`,
		`{"ts":"2020-01-01T00:10:00Z","run_id":"b","stage":"blocked","reason":"the build failed"}`,
		`{"ts":"2020-01-02T00:00:00Z","run_id":"b","source":"github","thread":"o/r#2","repo":"o/r","stage":"control","verb":"retry","via":"cli","answer":"accepted","why":"abox is running the task again."}`,
	)
	if r.Outcome != "blocked" || r.DurationS != 600 {
		t.Fatalf("%+v", r)
	}
}

func TestTheLedgerOf083ReadsAsBefore(t *testing.T) {
	session := `{"id":"s1","agent":"lead","parent":null,"model":"p/m","variant":"high","started_at":"2020-01-01T00:01:00Z","ended_at":"2020-01-01T00:05:00Z","cost_usd":0.5,"tokens":{"input":1,"output":2,"reasoning":3,"cache_read":4,"cache_write":5}}`
	r := one(t,
		`{"ts":"2020-01-01T00:00:00Z","run_id":"d","source":"github","thread":"o/r#1","repo":"o/r","stage":"run_started"}`,
		`{"ts":"2020-01-01T00:06:00Z","run_id":"d","source":"github","thread":"o/r#1","repo":"o/r","stage":"step","step":"export","phase":"start"}`,
		`{"ts":"2020-01-01T00:06:01Z","run_id":"d","source":"github","thread":"o/r#1","repo":"o/r","stage":"step","step":"export","phase":"end","ms":900,"outcome":"ok"}`,
		`{"ts":"2020-01-01T00:07:00Z","run_id":"d","source":"github","thread":"o/r#1","repo":"o/r","stage":"delivery","status":"delivered","change":"o/r#5","change_url":"https://github.com/o/r/pull/5","paths":["a.go"],"paths_more":3,"validation":[{"command":"true","code":0,"ms":12}],"cost_total_usd":0.5,"sessions":[`+session+`],"sessions_more":{"count":1,"cost_usd":0.1}}`,
		`{"ts":"2020-01-01T00:10:00Z","run_id":"d","source":"github","thread":"o/r#1","repo":"o/r","stage":"run_finished","verdict":"delivered","change":"o/r#5","cost_total_usd":0.5,"sessions":[`+session+`]}`,
	)
	if r.Outcome != "delivered" || r.DurationS != 600 || len(r.Models) != 1 || r.Models[0] != "p/m" || r.CostUSD == nil || r.CostUSD.String() != "0.5" {
		t.Fatalf("%+v", r)
	}
	b := one(t,
		`{"ts":"2020-01-01T00:00:00Z","run_id":"b","source":"github","thread":"o/r#2","repo":"o/r","stage":"run_started"}`,
		`{"ts":"2020-01-01T00:10:00Z","run_id":"b","stage":"blocked","reason":"the tests failed","cost_total_usd":0.5,"sessions":[`+session+`]}`,
	)
	if b.Outcome != "blocked" || b.DurationS != 600 || len(b.Models) != 1 || b.Models[0] != "p/m" {
		t.Fatalf("%+v", b)
	}
}

// A run's source, thread, repo and change; the JSON keys are the web's RunSummary's, in its order.
func TestARunsIdentityKeys(t *testing.T) {
	r := one(t,
		`{"ts":"2020-01-01T00:00:00Z","run_id":"a","source":"github","thread":"o/r#1","repo":"o/r","stage":"run_started","thread_url":"https://github.com/o/r/issues/1"}`,
		`{"ts":"2020-01-01T00:01:00Z","run_id":"a","source":"other","thread":"o/r#2","repo":"o/s","stage":"triage","change":"o/r#100"}`,
		`{"ts":"2020-01-01T00:02:00Z","run_id":"a","source":"github","thread":"o/r#1","repo":"o/r","stage":"delivery","change":"o/r#101","change_url":"https://github.com/o/r/pull/101"}`,
		`{"ts":"2020-01-01T00:03:00Z","run_id":"a","source":"github","thread":"o/r#1","repo":"o/r","stage":"run_finished","verdict":"delivered","change":101}`,
	)
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"run_id":"a","started":"2020-01-01T00:00:00Z","source":"github","thread":"o/r#1","repo":"o/r","kind":"run",` +
		`"trigger":null,"outcome":"delivered","reason":null,"change":"o/r#101","duration_s":180,"cost_usd":null,"review_rounds":null,` +
		`"last_review_verdict":null,"review_limit":null,"models":[]}`
	if string(data) != want {
		t.Errorf("%s\nwant %s", data, want)
	}
	if r = one(t, `{"ts":"2020-01-01T00:00:00Z","run_id":"a","source":"github","thread":"o/\u001b[2Jr#1","repo":"o/r","stage":"run_finished","change":"o/r#\u009b5"}`); r.Thread != "o/?[2Jr#1" || *r.Change != "o/r#?5" {
		t.Errorf("not cleaned: %+v", r)
	}
	if r = one(t, `{"ts":"2020-01-01T00:00:00Z","run_id":"a","repo":"o/r","stage":"run_started"}`); r.Source != nil || r.Thread != nil || r.Change != nil {
		t.Errorf("none: %+v", r)
	}
}

func TestShortID(t *testing.T) {
	for _, c := range []struct{ repo, id, want string }{
		{"o/r", "o/r#101", "#101"},
		{"o/r", "o/r#1", "#1"},
		{"o/r", "o/s#101", "o/s#101"},   // another repository's
		{"o/r", "o/rr#101", "o/rr#101"}, // a longer name that starts alike
		{"o/r", "o/r!101", "o/r!101"},   // not a # id
		{"o/r", "PROJ-7", "PROJ-7"},     // another form
		{"", "o/r#101", "o/r#101"},      // no repository
		{"o/r", "", ""},
	} {
		if got := ShortID(c.repo, c.id); got != c.want {
			t.Errorf("ShortID(%q, %q) = %q, want %q", c.repo, c.id, got, c.want)
		}
	}
}
