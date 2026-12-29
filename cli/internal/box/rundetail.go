package box

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The detail of one run from the ledger (`abox history RUN`); the web derives the same (runner observe/runs.ts).

type RunDetail struct {
	Run RunSummary `json:"run"`
	// Class and Recover: a blocked run's class and its recovery steps, a line each, from its blocked line.
	Class   string   `json:"class,omitempty"`
	Recover []string `json:"recover,omitempty"`
	// The change's high-risk files, its security-sensitive ones, and who approved the push of these. Approves:
	// the run whose held change this one only pushes.
	HighRisk   *RunFiles    `json:"high_risk,omitempty"`
	Guarded    *RunFiles    `json:"guarded,omitempty"`
	ApprovedBy string       `json:"approved_by,omitempty"`
	Approves   string       `json:"approves,omitempty"`
	Stages     []RunStage   `json:"stages"`
	Sessions   []RunSession `json:"sessions"`
	Steps      []RunStep    `json:"steps"`
}

type RunStage struct {
	TS     string `json:"ts"`
	Stage  string `json:"stage"`
	Detail string `json:"detail,omitempty"`
}

type RunSession struct {
	ID        string       `json:"id"`
	Agent     string       `json:"agent,omitempty"`
	Session   int64        `json:"session,omitempty"` // a lead's: its number in the task, in a run that handed off
	Parent    string       `json:"parent,omitempty"`
	Model     string       `json:"model,omitempty"`
	Variant   string       `json:"variant,omitempty"`
	StartedAt string       `json:"started_at,omitempty"`
	EndedAt   string       `json:"ended_at,omitempty"`
	CostUSD   *json.Number `json:"cost_usd"`
	Tokens    *Tokens      `json:"tokens,omitempty"`
	Unpriced  bool         `json:"unpriced,omitempty"`
}

type Tokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	Reasoning  int64 `json:"reasoning"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
}

type RunStep struct {
	Step    string `json:"step"`
	Started string `json:"started,omitempty"`
	Ended   string `json:"ended,omitempty"`
	MS      *int64 `json:"ms"`
	Outcome string `json:"outcome,omitempty"`
}

// A run has some ten events; a forged ledger may have thousands under one id. These bound a detail.
const (
	detailStagesMax   = 200
	detailSessionsMax = 200
	detailStepsMax    = 200
	detailTextMax     = 160
	detailRecoverMax  = 20
	detailRecoverText = 400
)

// classPattern: a BlockClass's form (runner run/blockclass.ts).
var classPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// RunIDsOf: the distinct run ids of the ledger's lines, in their order; only those that end with suffix ("" for all).
func RunIDsOf(ledger []byte, suffix string) []string {
	var ids []string
	seen := map[string]bool{}
	for _, line := range bytes.Split(ledger, []byte("\n")) {
		if !bytes.Contains(line, []byte(suffix)) {
			continue
		}
		ev, ok := parseEvent(string(line))
		if !ok || noRunLine(ev) {
			continue
		}
		id := ev.str("run_id")
		if id == "" || seen[id] || !strings.HasSuffix(id, suffix) {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

// blockOf: the class and the recovery steps of a run that ended blocked (its last blocked, cancelled or paused line),
// as agentd wrote them (`class`, `recover` its lines joined by a newline); none for a line from before.
func blockOf(evs []event) (string, []string) {
	for i := len(evs) - 1; i >= 0; i-- {
		switch evs[i].str("stage") {
		case "cancelled", "paused":
			return "", nil
		case "blocked":
			class := evs[i].str("class")
			if !classPattern.MatchString(class) {
				class = ""
			}
			var steps []string
			for _, line := range strings.Split(evs[i].str("recover"), "\n") {
				line = strings.TrimRight(line, " \t\r")
				if strings.TrimSpace(line) != "" && len(steps) < detailRecoverMax {
					steps = append(steps, short(line, detailRecoverText))
				}
			}
			return class, steps
		}
	}
	return "", nil
}

func DetailOf(ledger []byte, runID string, now time.Time) (RunDetail, bool) {
	var evs []event
	for _, line := range strings.Split(string(ledger), "\n") {
		ev, ok := parseEvent(line)
		if !ok || ev.str("run_id") != runID || noRunLine(ev) {
			continue
		}
		evs = append(evs, ev)
	}
	if len(evs) == 0 {
		return RunDetail{}, false
	}
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].str("ts") < evs[j].str("ts") })
	d := RunDetail{Run: summarize(evs, now), Stages: []RunStage{}, Sessions: []RunSession{}, Steps: []RunStep{}}
	d.Run.sanitize()
	d.Class, d.Recover = blockOf(evs)
	d.HighRisk, d.Guarded = filesOf(evs, "high_risk"), filesOf(evs, "guarded")
	d.ApprovedBy, d.Approves = approvedBy(evs), approvesOf(evs)
	open := map[string]int{}
	repo := evs[0].str("repo") // the run's (its first line's): a change reads short next to it
	for _, ev := range evs {
		stage := ev.str("stage")
		if stage != "step" {
			if len(d.Stages) < detailStagesMax {
				d.Stages = append(d.Stages, RunStage{TS: ev.str("ts"), Stage: short(stage, 80), Detail: stageDetail(ev, repo)})
			}
			continue
		}
		name := short(ev.str("step"), 40)
		if name == "" || len(d.Steps) >= detailStepsMax {
			continue
		}
		switch ev.str("phase") {
		case "start":
			d.Steps = append(d.Steps, RunStep{Step: name, Started: ev.str("ts")})
			open[name] = len(d.Steps) - 1
		case "end":
			i, started := open[name]
			delete(open, name)
			if !started {
				d.Steps = append(d.Steps, RunStep{Step: name})
				i = len(d.Steps) - 1
			}
			d.Steps[i].Ended = ev.str("ts")
			if n, ok := ev["ms"].(json.Number); ok {
				if ms, err := n.Int64(); err == nil {
					d.Steps[i].MS = &ms
				}
			}
			d.Steps[i].Outcome = short(ev.str("outcome"), 20)
		}
	}
	// the sessions of the last event that lists them (the closing events carry the whole tree)
	for i := len(evs) - 1; i >= 0; i-- {
		list, ok := evs[i]["sessions"].([]any)
		if !ok {
			continue
		}
		for _, item := range list {
			obj, ok := item.(map[string]any)
			if !ok || len(d.Sessions) >= detailSessionsMax {
				continue
			}
			id, _ := obj["id"].(string)
			if id == "" {
				continue
			}
			s := RunSession{ID: short(id, 128), Agent: sessionField(obj, "agent", 40), Parent: sessionField(obj, "parent", 128),
				Model: sessionField(obj, "model", 120), Variant: sessionField(obj, "variant", 40), StartedAt: sessionField(obj, "started_at", 40),
				EndedAt: sessionField(obj, "ended_at", 40), Unpriced: obj["unpriced"] == true}
			if n, ok := obj["cost_usd"].(json.Number); ok {
				s.CostUSD = &n
			}
			if t, ok := obj["tokens"].(map[string]any); ok {
				count := func(key string) int64 {
					if n, ok := t[key].(json.Number); ok {
						if v, err := n.Int64(); err == nil {
							return v
						}
					}
					return 0
				}
				s.Tokens = &Tokens{Input: count("input"), Output: count("output"), Reasoning: count("reasoning"),
					CacheRead: count("cache_read"), CacheWrite: count("cache_write")}
			}
			d.Sessions = append(d.Sessions, s)
		}
		break
	}
	numberLeads(d.Sessions, evs)
	return d, true
}

// numberLeads gives each lead's session its number in the task, in a run that handed off: the first rotated line has the
// number of the second one here (a resumed task's run does not begin at 1). The web does the same (runner observe/runs.ts).
func numberLeads(sessions []RunSession, evs []event) {
	next := int64(0)
	for _, ev := range evs {
		if ev.str("stage") == "rotated" {
			next = handedTo(ev) - 1
			break
		}
	}
	for i := range sessions {
		if s := &sessions[i]; next > 0 && s.Agent == "lead" && s.Parent == "" {
			s.Session = next
			next++
		}
	}
}

// handedTo: the number of the session that a rotated line opened; 1 when it names none.
func handedTo(ev event) int64 {
	if n, ok := ev["number"].(json.Number); ok {
		if v, err := n.Int64(); err == nil && v > 1 {
			return v
		}
	}
	return 1
}

// Name is the session's agent, and a lead's with its number: "lead, session 2".
func (s RunSession) Name() string {
	if s.Session == 0 {
		return s.Agent
	}
	return fmt.Sprintf("%s, session %d", s.Agent, s.Session)
}

func stageDetail(ev event, repo string) string {
	var parts []string
	if ev.str("stage") == "rotated" {
		if n := handedTo(ev); n > 1 {
			parts = append(parts, fmt.Sprintf("to session %d", n))
		}
		if checks := ev.str("checks"); checks != "" {
			parts = append(parts, "(checks: "+short(checks, 20)+")")
		}
	}
	for _, key := range []string{"outcome", "verdict", "status", "reason", "error"} {
		if s := ev.str(key); s != "" {
			line, _, _ := strings.Cut(s, "\n")
			if key == "reason" && ev.str("stage") == "paused" {
				line = PauseWords(line)
			}
			parts = append(parts, short(line, detailTextMax))
			break
		}
	}
	if change, ok := ev["change"].(string); ok && change != "" {
		parts = append(parts, "PR "+short(ShortID(repo, change), detailTextMax))
	}
	return strings.Join(parts, " ")
}

func sessionField(obj map[string]any, key string, n int) string {
	s, _ := obj[key].(string)
	return short(s, n)
}

func short(s string, n int) string { return cleanString(runeSlice(s, n)) }
