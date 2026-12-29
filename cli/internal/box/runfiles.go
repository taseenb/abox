package box

import (
	"encoding/json"
	"fmt"
)

// The files of a run's change that a person looks at first, and the wait of a change that has security-sensitive
// ones: agentd pushes it only when a person approves. The web derives the same (runner observe/runs.ts).

// pushReason: the reason on the paused line of a run whose change waits for approval to push.
const pushReason = "push"

// PushWords are pushReason as a person reads it.
const PushWords = "waits for approval to push"

// RunFiles is a list of files as a ledger's line keeps it: the first ones, and how many more there are.
type RunFiles struct {
	List []string `json:"list"`
	More int64    `json:"more,omitempty"`
}

const (
	detailFilesMax = 200
	detailFileText = 300
	filesShown     = 20
)

// changeLine: a line about the run's change: a delivery's, or the last one of a run whose change waits for approval.
func changeLine(ev event) bool {
	switch ev.str("stage") {
	case "delivery", "correction_delivery":
		return true
	case "paused":
		return ev.str("reason") == pushReason
	}
	return false
}

// filesOf: the files the last line about the change lists under key; nil when none does, or it lists none.
func filesOf(evs []event, key string) *RunFiles {
	for i := len(evs) - 1; i >= 0; i-- {
		listed, ok := evs[i][key].([]any)
		if !ok || !changeLine(evs[i]) {
			continue
		}
		f := RunFiles{List: []string{}}
		if n, ok := evs[i][key+"_more"].(json.Number); ok {
			if more, err := n.Int64(); err == nil && more > 0 {
				f.More = more
			}
		}
		for _, v := range listed {
			path, ok := v.(string)
			switch {
			case !ok:
			case len(f.List) < detailFilesMax:
				f.List = append(f.List, short(path, detailFileText))
			default:
				f.More++
			}
		}
		if len(f.List) == 0 && f.More == 0 {
			return nil
		}
		return &f
	}
	return nil
}

// approvedBy: who approved the push, as the last line about the change says.
func approvedBy(evs []event) string {
	for i := len(evs) - 1; i >= 0; i-- {
		if changeLine(evs[i]) {
			return short(evs[i].str("approved_by"), 80)
		}
	}
	return ""
}

// approvesOf: the run whose held change this one pushes, when it only carries out an approval ("": none).
func approvesOf(evs []event) string {
	for _, ev := range evs {
		if ev.str("stage") == "run_started" {
			return short(ev.str("approves"), 80)
		}
	}
	return ""
}

// Lines are the files a terminal shows, a line each: the first ones, then how many more there are.
func (f *RunFiles) Lines() []string {
	if f == nil {
		return nil
	}
	shown := f.List[:min(len(f.List), filesShown)]
	lines := append([]string{}, shown...)
	if more := int64(len(f.List)-len(shown)) + f.More; more > 0 {
		lines = append(lines, fmt.Sprintf("and %d more", more))
	}
	return lines
}

// WaitsForPush: the run ended with a change that waits for a person's approval to push.
func (r RunSummary) WaitsForPush() bool {
	return Text(r.Outcome) == "paused" && r.Reason != nil && *r.Reason == pushReason
}

// ReasonWords are the run's reason as a person reads it ("": none): agentd's own words, but for a hold's.
func (r RunSummary) ReasonWords() string {
	switch {
	case r.Reason == nil:
		return ""
	case r.WaitsForPush():
		return PushWords
	}
	return *r.Reason
}

// PauseWords are the reason of a pause or a handoff in words; any but a hold's as it is.
func PauseWords(reason string) string {
	if reason == pushReason {
		return PushWords
	}
	return reason
}

// GuardedWords say where the security-sensitive files stand: who approved them, or that they wait; "" when neither.
func (d RunDetail) GuardedWords() string {
	switch {
	case d.ApprovedBy != "":
		return "approved by " + d.ApprovedBy
	case d.Run.WaitsForPush():
		return "waiting for approval"
	}
	return ""
}
