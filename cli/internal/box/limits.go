package box

import (
	"fmt"
	"regexp"
	"strings"
)

// The box's limits (config.json's limits) as the typed Config reads them, and the stalled-run keys' checks (the
// runner's twin: runner/src/config-limits.ts; both pinned by cli/testdata/config-vectors.json).

// DefaultStallMin: limits.stall_min when absent, in minutes.
const DefaultStallMin = 10

// DefaultMaxSessions: limits.max_sessions when absent: the most sessions a task may use before it pauses.
const DefaultMaxSessions = 50

// DefaultMaxQuestionRounds: limits.max_question_rounds when absent: the question rounds a task may ask, triage and the
// lead together; MaxQuestionRounds its bound (the agent-harness@1 contract's MAX_QUESTION_ROUNDS).
const (
	DefaultMaxQuestionRounds = 5
	MaxQuestionRounds        = 10
)

// The bounds of a repository's or a project's handoff_tokens: the lead's context at which it hands off.
const (
	MinHandoffTokens = 20_000
	MaxHandoffTokens = 2_000_000
)

type Limits struct {
	MaxFixLoops        Number       `config:"max_fix_loops"`
	MaxCostPerRunUSD   Number       `config:"max_cost_per_run_usd"`
	MaxCostPerDayUSD   Number       `config:"max_cost_per_day_usd"`
	TrailRetentionDays Number       `config:"trail_retention_days"`
	TrailMaxMB         Number       `config:"trail_max_mb"`
	MaxParallelRuns    ParallelRuns `config:"max_parallel_runs"`
	MaxBuildersPerRun  Number       `config:"max_builders_per_run"`
	StallMin           Number       `config:"stall_min"`
	stallNudge         *bool        `config:"stall_nudge"`
	MaxRunMin          Number       `config:"max_run_min"`
	MaxSessions        Number       `config:"max_sessions"`
	MaxQuestionRounds  Number       `config:"max_question_rounds"`
}

// ParallelRuns is limits.max_parallel_runs: "auto" or another word (text), or a number (n); both empty when absent.
type ParallelRuns struct {
	text string
	n    Number
	// invalid: a value neither a string nor a number (true, an object), never read as absent.
	invalid bool
}

// Override: the admin's number of parallel runs, 0 when absent or auto; false unless auto or a whole 1..MaxSlots.
func (p ParallelRuns) Override() (int, bool) {
	if p.invalid {
		return 0, false
	}
	if p.text != "" {
		return 0, p.text == "auto"
	}
	if p.n == "" {
		return 0, true
	}
	if f, ok := p.n.Float(); ok && whole(f) && f >= 1 && f <= MaxSlots {
		return int(f), true
	}
	return 0, false
}

// BuildersPerRun: limits.max_builders_per_run, 1 when absent or out of range.
func (l Limits) BuildersPerRun() int {
	if n, ok := l.MaxBuildersPerRun.Int(); ok && n >= 1 && n <= MaxBuildersPerRun {
		return n
	}
	return 1
}

func limitsFrom(l any) Limits {
	n := func(key string) Number { return numberOf(field(l, key)) }
	out := Limits{MaxFixLoops: n("max_fix_loops"), MaxCostPerRunUSD: n("max_cost_per_run_usd"),
		MaxCostPerDayUSD: n("max_cost_per_day_usd"), TrailRetentionDays: n("trail_retention_days"),
		TrailMaxMB: n("trail_max_mb"), MaxBuildersPerRun: n("max_builders_per_run"),
		StallMin: n("stall_min"), stallNudge: boolPtr(field(l, "stall_nudge")), MaxRunMin: n("max_run_min"),
		MaxSessions: n("max_sessions"), MaxQuestionRounds: n("max_question_rounds")}
	switch p := field(l, "max_parallel_runs").(type) {
	case nil:
	case string:
		out.MaxParallelRuns.text = p
	default:
		out.MaxParallelRuns.n = numberOf(p)
		out.MaxParallelRuns.invalid = out.MaxParallelRuns.n == ""
	}
	return out
}

// StallWindowMin: limits.stall_min in minutes (0: the check is off), DefaultStallMin when absent or not a number >= 0.
func (l Limits) StallWindowMin() float64 {
	if f, ok := l.StallMin.Float(); ok && f >= 0 {
		return f
	}
	return DefaultStallMin
}

// StallNudge: limits.stall_nudge, true when absent.
func (l Limits) StallNudge() bool { return l.stallNudge == nil || *l.stallNudge }

// stallLimits: the stalled-run keys and max_sessions, each optional and checked by presence (a recorded null is an
// error).
func (v *validation) stallLimits(l *Object) {
	if has(l, "stall_min") {
		if f, ok := number(field(l, "stall_min")); !ok || f < 0 {
			v.add("limits.stall_min", "must be a number >= 0 (0 turns the stalled-run check off)")
		}
	}
	if has(l, "stall_nudge") {
		if _, ok := field(l, "stall_nudge").(bool); !ok {
			v.add("limits.stall_nudge", "must be true or false")
		}
	}
	if has(l, "max_run_min") {
		if f, ok := number(field(l, "max_run_min")); !ok || f < 0 {
			v.add("limits.max_run_min", "must be a number >= 0 (0 turns the limit off)")
		}
	}
	if has(l, "max_sessions") {
		if f, ok := number(field(l, "max_sessions")); !ok || !whole(f) || f < 1 {
			v.add("limits.max_sessions", "must be a whole number >= 1")
		}
	}
	if has(l, "max_question_rounds") {
		if f, ok := number(field(l, "max_question_rounds")); !ok || !whole(f) || f < 0 || f > MaxQuestionRounds {
			v.add("limits.max_question_rounds", fmt.Sprintf("must be a whole number from 0 to %d (0: no questions)", MaxQuestionRounds))
		}
	}
}

// handoffTokens: a repository's or a project's handoff_tokens, optional, a whole number from MinHandoffTokens to
// MaxHandoffTokens (the runner's handoffTokensOf).
func (v *validation) handoffTokens(o *Object, p string) {
	if !has(o, "handoff_tokens") {
		return
	}
	if f, ok := number(field(o, "handoff_tokens")); !ok || !whole(f) || f < MinHandoffTokens || f > MaxHandoffTokens {
		v.add(p+".handoff_tokens", fmt.Sprintf("must be a whole number from %d to %d", MinHandoffTokens, MaxHandoffTokens))
	}
}

// planFolder: a repository's plan_folder, optional (default "plans"): a relative path of at most 100 characters, its
// segments of letters, digits, ".", "_" and "-", none "." or "..", not .git or under it (the runner's planFolderOf).
func (v *validation) planFolder(o *Object, p string) {
	if !has(o, "plan_folder") {
		return
	}
	if s, ok := field(o, "plan_folder").(string); !ok || !ValidPlanFolder(s) {
		v.add(p+".plan_folder", "must be a relative folder such as plans, at most 100 characters: letters, digits, '.', '_' and '-' between slashes, no '..' and no .git")
	}
}

var planSegment = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// ValidPlanFolder: the plan_folder rule (planFolder's).
func ValidPlanFolder(s string) bool {
	if s == "" || len(s) > 100 {
		return false
	}
	for _, seg := range strings.Split(s, "/") {
		if !planSegment.MatchString(seg) || seg == "." || seg == ".." || strings.EqualFold(seg, ".git") {
			return false
		}
	}
	return true
}
