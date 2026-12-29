package box

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
)

// StatusDoc is agentd's status.json (runner/src/status-types.ts), decoded strictly: an unknown key is a problem named
// by key. cli/testdata/status-doc.json, written by the runner's test with every key, ties the two. Numbers are kept as
// written; a null reads as the zero value.
type StatusDoc struct {
	PID          json.Number     `json:"pid"`
	UpdatedAt    string          `json:"updated_at"`
	State        string          `json:"state"`
	Heartbeat    string          `json:"heartbeat"`
	LastPollAt   string          `json:"last_poll_at"`
	Server       StatusServer    `json:"server"`
	Runs         []RunStatus     `json:"runs"`
	Queue        []QueueEntry    `json:"queue"`
	QueueLen     json.Number     `json:"queue_len"`
	Capacity     *CapacityStatus `json:"capacity"`
	LastOutcome  *LastOutcome    `json:"last_outcome"`
	Models       *StatusModels   `json:"models"`
	ModelProblem string          `json:"model_problem"`
	// ModelsUnchecked: the default harness was idle (it starts on use), so agentd checks its models at its first run.
	ModelsUnchecked   bool                    `json:"models_unchecked"`
	BudgetRunUSD      json.Number             `json:"budget_run_usd"`
	SpendTodayUSD     json.Number             `json:"spend_today_usd"`
	SpendDay          string                  `json:"spend_day"`
	BudgetDayUSD      json.Number             `json:"budget_day_usd"`
	ReservedUSD       json.Number             `json:"reserved_usd"`
	UnpricedModels    []string                `json:"unpriced_models"`
	Error             string                  `json:"error"`
	HostAway          bool                    `json:"host_away"` // agentd waits at its start for a repo host that is away
	RateLimitedUntil  string                  `json:"rate_limited_until"`
	Sources           map[string]SourceStatus `json:"sources"`
	RepoHost          *RepoHostStatus         `json:"repo_host"`
	RateLimitAttempts json.Number             `json:"rate_limit_attempts"`
	RateLimitScope    string                  `json:"rate_limit_scope"`
	TrailErrors       json.Number             `json:"trail_errors"`
	RestartOwed       []string                `json:"restart_owed"`
	Reload            *ReloadStatus           `json:"reload"`
	Waiting           string                  `json:"waiting"`
	Warnings          []string                `json:"warnings"`
	// Refusals: the replies agentd sent to people not on the people list, newest first, the last 20.
	Refusals []Refusal `json:"refusals"`
}

// Refusal is one reply to a person not on the people list: when, who (SOURCE:ID as given), the thread and repository.
type Refusal struct {
	At     string `json:"at"`
	Person string `json:"person"`
	Name   string `json:"name"`
	Thread string `json:"thread"`
	Repo   string `json:"repo"`
}

// StatusServer is the harness's server agentd works with.
type StatusServer struct {
	URL     string      `json:"url"`
	Version string      `json:"version"`
	PID     json.Number `json:"pid"`
}

// RunStatus is one run in flight; a waiting one holds no slot and says why it waits (Waiting).
type RunStatus struct {
	RunID             string        `json:"run_id"`
	Source            string        `json:"source"`
	Thread            string        `json:"thread"`
	Repo              string        `json:"repo"`
	Project           string        `json:"project,omitempty"`
	Repos             []string      `json:"repos,omitempty"` // every repository a project's run may change
	Title             string        `json:"title"`
	Type              string        `json:"type,omitempty"` // what the triager says the task is
	Phase             string        `json:"phase"`
	Plan              bool          `json:"plan,omitempty"` // it writes a plan: no builder and no reviewer follow
	Slot              json.Number   `json:"slot"`
	Waiting           *RunWaiting   `json:"waiting"`
	SessionID         string        `json:"session_id"`
	Session           json.Number   `json:"session,omitempty"` // the lead session's number in its task; empty while the run has not handed off
	Harness           string        `json:"harness,omitempty"`
	Change            string        `json:"change"`
	StartedAt         string        `json:"started_at"`
	LastProgressAt    string        `json:"last_progress_at"`
	LastActivityAt    string        `json:"last_activity_at"` // its agents' last activity; empty before the first
	CostUSD           json.Number   `json:"cost_usd"`
	CostUnpriced      bool          `json:"cost_unpriced"`
	ReviewRounds      json.Number   `json:"review_rounds"`
	LastReviewVerdict string        `json:"last_review_verdict"`
	Step              string        `json:"step"`
	Agents            []AgentStatus `json:"agents"`
	AgentsMore        json.Number   `json:"agents_more"`
}

// RunWaiting is why a waiting run waits, since when, and the run it waits for.
type RunWaiting struct {
	Reason  string      `json:"reason"`
	Since   string      `json:"since"`
	Blocker json.Number `json:"blocker"`
}

// AgentStatus is one of a run's agent sessions.
type AgentStatus struct {
	Session   string      `json:"session"`
	Number    json.Number `json:"number,omitempty"` // a lead's: its session's number in the task, once the run has handed off
	Agent     string      `json:"agent"`
	Parent    string      `json:"parent"`
	Model     string      `json:"model"`
	State     string      `json:"state"`
	StartedAt string      `json:"started_at"`
	CostUSD   json.Number `json:"cost_usd"`
}

// QueueEntry is one thread waiting for a slot.
type QueueEntry struct {
	Source   string `json:"source"`
	Thread   string `json:"thread"`
	Repo     string `json:"repo"`
	Project  string `json:"project,omitempty"`
	QueuedAt string `json:"queued_at"`
}

// CapacityStatus is the box's parallel runs: its slots, what it could carry and what limits it.
type CapacityStatus struct {
	Slots           json.Number      `json:"slots"`
	Computed        json.Number      `json:"computed"`
	LimitedBy       string           `json:"limited_by"`
	Override        json.Number      `json:"override"`
	Problem         string           `json:"problem"`
	HeadroomRefusal *HeadroomRefusal `json:"headroom_refusal"`
}

// HeadroomRefusal is the last start the box refused for want of memory or disk.
type HeadroomRefusal struct {
	Reason string `json:"reason"`
	At     string `json:"at"`
}

// LastOutcome is the last run's end, in the ledger's words.
type LastOutcome struct {
	RunID   string `json:"run_id"`
	Source  string `json:"source"`
	Thread  string `json:"thread"`
	Repo    string `json:"repo"`
	Project string `json:"project,omitempty"`
	Outcome string `json:"outcome"`
	At      string `json:"at"`
	Reason  string `json:"reason"`
}

// StatusModels is the model each role runs.
type StatusModels struct {
	Triage   string `json:"triage"`
	Lead     string `json:"lead"`
	Builder  string `json:"builder"`
	Reviewer string `json:"reviewer"`
	Explorer string `json:"explorer"`
}

// ReloadStatus is agentd's last reload: when, the digest of what it read, and on a refusal why.
type ReloadStatus struct {
	At     string `json:"at"`
	Digest string `json:"digest"`
	Error  string `json:"error"`
}

// SourceStatus is one event source's state and identity (the repo host's: auth and unserved repositories too).
type SourceStatus struct {
	State string            `json:"state"`
	Error string            `json:"error"`
	Auth  string            `json:"auth"`
	Login string            `json:"login"`
	Repos map[string]string `json:"repos"`
	Words *SourceWords      `json:"words"`
}

// SourceWords is a source's words for a thread.
type SourceWords struct {
	Thread  string `json:"thread"`
	Threads string `json:"threads"`
}

// RepoHostStatus is the repo host: its name (its provider's id), auth and state.
type RepoHostStatus struct {
	Name  string     `json:"name"`
	Auth  string     `json:"auth"`
	State string     `json:"state"`
	Words *HostWords `json:"words"`
}

// HostWords is the repo host's words for a change.
type HostWords struct {
	Change  string `json:"change"`
	Changes string `json:"changes"`
	Short   string `json:"short"`
}

var unknownField = regexp.MustCompile(`^json: unknown field "(.*)"$`)

// ReadStatusDoc decodes status.json strictly: an unknown key or a wrong type is refused by name.
func ReadStatusDoc(data []byte) (*StatusDoc, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var doc StatusDoc
	if err := dec.Decode(&doc); err != nil {
		if m := unknownField.FindStringSubmatch(err.Error()); m != nil {
			return nil, fmt.Errorf("status.json: unknown key %q", m[1])
		}
		return nil, fmt.Errorf("status.json: %w", err)
	}
	if dec.More() {
		return nil, fmt.Errorf("status.json: more than one JSON value")
	}
	return &doc, nil
}

// Holding is the runs that hold a slot (a waiting one does not).
func (d *StatusDoc) Holding() []RunStatus {
	if d == nil {
		return nil
	}
	var out []RunStatus
	for _, run := range d.Runs {
		if run.Phase != "waiting" {
			out = append(out, run)
		}
	}
	return out
}

// Words reads the words of source's runs (nil: none), checked as agentd checks them, neutral where missing.
func (d *StatusDoc) Words(source string) Words {
	w := NeutralWords
	if d == nil {
		return w
	}
	if s, ok := d.Sources[source]; ok && s.Words != nil && wordPattern.MatchString(s.Words.Thread) {
		w.Thread = s.Words.Thread
	}
	if h := d.RepoHost; h != nil && h.Words != nil && wordPattern.MatchString(h.Words.Change) {
		w.Change = h.Words.Change
	}
	return w
}

// SpendToday is today's spend ("" none): a file stamped with another UTC day counts as nothing.
func (d *StatusDoc) SpendToday(today string) string {
	if d == nil {
		return ""
	}
	spent := d.SpendTodayUSD.String()
	if spent == "" {
		return ""
	}
	if d.SpendDay != "" && d.SpendDay != today {
		return "0"
	}
	return spent
}
