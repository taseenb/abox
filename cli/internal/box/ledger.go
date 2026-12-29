package box

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// The run ledger, runs.jsonl: one JSON event per line, written by the daemon, read by `abox history`.

// It grows for the box's life, so readers read it from its end, LedgerBlock bytes at a time, up to LedgerLimit.
var (
	LedgerBlock int64 = 1 << 20
	LedgerLimit int64 = 64 << 20
)

// LedgerFile is the ledger's path on the box.
func LedgerFile(p Paths) string { return AgentdStateFile(p, "runs.jsonl") }

// Words are a run's words for its thread and its change, as agentd's status.json says them; NeutralWords when none.
type Words struct {
	Thread string `json:"thread"`
	Change string `json:"change"`
}

var NeutralWords = Words{Thread: "thread", Change: "change"}

var wordPattern = regexp.MustCompile("^[^ \\x00-\\x1f\\x7f\\\\`*_{}\\[\\]<>()#+!|~](?:[^\\x00-\\x1f\\x7f\\\\`*_{}\\[\\]<>()#+!|~]{0,30}[^ \\x00-\\x1f\\x7f\\\\`*_{}\\[\\]<>()#+!|~])?$")

// OutcomeWords: the faces' words for the ledger's repo-host words (`--json` prints the ledger's; unknown shown as is).
func OutcomeWords(w Words) map[string]string {
	return map[string]string{
		"thread-closed": w.Thread + " closed",
		"change-merged": w.Change + " merged",
		"change-closed": w.Change + " closed",
		"change":        w.Change,
		"thread_closed": w.Thread + " closed",
		"change_ended":  w.Change + " ended",
		"rotated":       "handed off",
	}
}

// Shown is a ledger word as the faces show it, in w (OutcomeWords).
func Shown(w Words, word string) string {
	if shown, ok := OutcomeWords(w)[word]; ok {
		return shown
	}
	return word
}

// A run's source, thread and repo are its first line's; its change is the last string change of its lines.
type RunSummary struct {
	RunID             string       `json:"run_id"`
	Started           string       `json:"started"`
	Source            any          `json:"source"`
	Thread            any          `json:"thread"`
	Repo              any          `json:"repo"`
	Kind              string       `json:"kind"`
	Trigger           any          `json:"trigger"`
	Outcome           any          `json:"outcome"`
	Reason            *string      `json:"reason"`
	Change            *string      `json:"change"`
	DurationS         int64        `json:"duration_s"`
	CostUSD           *json.Number `json:"cost_usd"`
	ReviewRounds      *json.Number `json:"review_rounds"`
	LastReviewVerdict *string      `json:"last_review_verdict"`
	ReviewLimit       *string      `json:"review_limit"`
	Models            []string     `json:"models"`
	// Harness: the harness the run started on (its run_started line's); none when the line has none.
	Harness string `json:"harness,omitempty"`
	// Project and Repos: a project run's project and every member's repository, the origin first (its run_started
	// line's); a plain run has neither.
	Project string   `json:"project,omitempty"`
	Repos   []string `json:"repos,omitempty"`
	// Words: the run's words (WordsOf), when agentd's status gave its providers' (`abox history` fills them on the box).
	Words *Words `json:"words,omitempty"`
}

// RunWords are r's words, the neutral ones when it has none.
func (r RunSummary) RunWords() Words {
	if r.Words != nil {
		return *r.Words
	}
	return NeutralWords
}

var tsPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?Z$`)

type event map[string]any

func parseEvent(line string) (event, bool) {
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	if _, ok := obj["run_id"].(string); !ok {
		return nil, false
	}
	ts, ok := obj["ts"].(string)
	if !ok || !tsPattern.MatchString(ts) {
		return nil, false
	}
	return event(obj), true
}

func (e event) str(key string) string { s, _ := e[key].(string); return s }

func truthy(v any) bool { return v != nil && v != false }

// adminTrigger names an admin's retry, which has no author: "admin (via web|cli)", or "admin" when the line does not say.
func adminTrigger(via any) string {
	if via == "web" || via == "cli" {
		return "admin (via " + via.(string) + ")"
	}
	return "admin"
}

func secs(ts string) (int64, bool) {
	if i := strings.LastIndex(ts, "."); i >= 0 && strings.HasSuffix(ts, "Z") {
		ts = ts[:i] + "Z"
	}
	t, err := time.Parse("2006-01-02T15:04:05Z", ts)
	if err != nil {
		return 0, false
	}
	return t.Unix(), true
}

func runeSlice(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// RunFilter: the runs of a repository (Repo) or of a project (Project), each compared without case; the zero filter
// keeps every run.
type RunFilter struct{ Repo, Project string }

func (f RunFilter) none() bool { return f.Repo == "" && f.Project == "" }

// SummarizeOf returns f's runs of a ledger, oldest first, skipping unusable lines (a crash can tear the last). Every
// string is made terminal-safe: the file is the service account's and the output goes to a root terminal.
func SummarizeOf(ledger []byte, f RunFilter, now time.Time) []RunSummary {
	groups := map[string][]event{}
	var ids []string
	for _, line := range strings.Split(string(ledger), "\n") {
		ev, ok := parseEvent(line)
		if !ok || noRunLine(ev) {
			continue
		}
		id := ev.str("run_id")
		if _, seen := groups[id]; !seen {
			ids = append(ids, id)
		}
		groups[id] = append(groups[id], ev)
	}
	sort.Strings(ids)
	runs := make([]RunSummary, 0, len(ids))
	for _, id := range ids {
		evs := groups[id]
		sort.SliceStable(evs, func(i, j int) bool { return evs[i].str("ts") < evs[j].str("ts") })
		runs = append(runs, summarize(evs, now))
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].Started < runs[j].Started })
	if !f.none() {
		kept := runs[:0]
		for _, r := range runs {
			if r.Matches(f) {
				kept = append(kept, r)
			}
		}
		runs = kept
	}
	for i := range runs {
		runs[i].sanitize()
	}
	return runs
}

func summarize(evs []event, now time.Time) RunSummary {
	first := evs[0]
	var start, ended, finished, released, waiting event
	for _, ev := range evs {
		switch ev.str("stage") {
		case "run_started":
			if start == nil {
				start = ev
			}
		case "blocked", "cancelled", "paused":
			// blocked, or cancelled by a person's or an admin's stop, or paused: its work kept
			ended = ev
		case "run_finished":
			finished = ev
		case "claim_released":
			released = ev
		case "build_waiting":
			// the run waits for another of its repository, until a build or correction of it starts
			waiting = ev
		case "build_started", "correction_started":
			waiting = nil
		}
	}
	var outcome any
	switch {
	case ended != nil:
		outcome = ended.str("stage")
	case finished != nil:
		outcome = "finished"
		if v := finished["verdict"]; truthy(v) {
			outcome = v
		}
	case released != nil:
		outcome = "released"
	case waiting != nil:
		outcome = "waiting"
	default:
		outcome = "running"
	}
	r := RunSummary{
		RunID:   first.str("run_id"),
		Started: first.str("ts"),
		Source:  first["source"],
		Thread:  first["thread"],
		Repo:    first["repo"],
		Kind:    "run",
		Outcome: outcome,
		Models:  []string{},
	}
	if start != nil {
		if ts, ok := start["ts"].(string); ok {
			r.Started = ts
		}
		if start["correction"] == true {
			r.Kind = "correction"
		}
		if s, ok := start["project"].(string); ok && s != "" {
			r.Project = s
		}
		if s, ok := start["harness"].(string); ok && s != "" {
			r.Harness = s
		}
		// a run's members whatever project holds (repos ?? [repo]); a plain run's line has none
		list, _ := start["repos"].([]any)
		for _, v := range list {
			if s, ok := v.(string); ok && s != "" {
				r.Repos = append(r.Repos, s)
			}
		}
		if trigger, ok := start["trigger"].(map[string]any); ok && trigger["kind"] == "admin" && (trigger["author"] == nil || trigger["author"] == "") {
			r.Trigger = adminTrigger(trigger["via"])
		} else if ok && truthy(trigger["author"]) {
			r.Trigger = trigger["author"]
		}
	}
	why := ended
	if outcome == "waiting" {
		why = waiting
	}
	if why != nil {
		if reason, ok := why["reason"].(string); ok && reason != "" {
			line, _, _ := strings.Cut(reason, "\n")
			line = runeSlice(line, 160)
			r.Reason = &line
		}
	}
	for _, ev := range evs {
		if s, ok := ev["change"].(string); ok {
			r.Change = &s
		}
		if n, ok := ev["cost_total_usd"].(json.Number); ok {
			r.CostUSD = &n
		}
		if n, ok := ev["review_rounds"].(json.Number); ok {
			if f, err := n.Float64(); err == nil && f >= 0 && f == float64(int64(f)) {
				r.ReviewRounds = &n
			}
		}
		if s, ok := ev["last_review_verdict"].(string); ok {
			s = runeSlice(s, 20)
			r.LastReviewVerdict = &s
		}
		if s, ok := ev["review_limit"].(string); ok {
			s = runeSlice(s, 20)
			r.ReviewLimit = &s
		}
	}
	seen := map[string]bool{}
	add := func(v any) {
		if s, ok := v.(string); ok && !seen[s] {
			seen[s] = true
			r.Models = append(r.Models, s)
		}
	}
	for _, ev := range evs {
		add(ev["model"])
		var sessions []any
		switch s := ev["sessions"].(type) {
		case []any:
			sessions = s
		case map[string]any:
			keys := make([]string, 0, len(s))
			for k := range s {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				sessions = append(sessions, s[k])
			}
		}
		for _, sess := range sessions {
			if obj, ok := sess.(map[string]any); ok {
				add(obj["model"])
			}
		}
	}
	sort.Strings(r.Models)
	// a run in flight has lasted until now, not until its last event
	begin, ok1 := secs(first.str("ts"))
	end, ok2 := secs(evs[len(evs)-1].str("ts"))
	if outcome == "running" || outcome == "waiting" {
		end, ok2 = now.Unix(), true
	}
	if ok1 && ok2 && end > begin {
		r.DurationS = end - begin
	}
	return r
}

func unsafeRune(c rune) bool {
	return c <= 0x08 || (c >= 0x0b && c <= 0x1f) || (c >= 0x7f && c <= 0x9f)
}

func cleanString(s string) string {
	return strings.Map(func(c rune) rune {
		if unsafeRune(c) {
			return '?'
		}
		return c
	}, s)
}

func cleanValue(v any) any {
	switch x := v.(type) {
	case string:
		return cleanString(x)
	case []any:
		for i := range x {
			x[i] = cleanValue(x[i])
		}
	case map[string]any:
		for k := range x {
			x[k] = cleanValue(x[k])
		}
	}
	return v
}

func (r *RunSummary) sanitize() {
	r.RunID, r.Started, r.Kind = cleanString(r.RunID), cleanString(r.Started), cleanString(r.Kind)
	r.Source, r.Thread, r.Repo = cleanValue(r.Source), cleanValue(r.Thread), cleanValue(r.Repo)
	r.Trigger, r.Outcome = cleanValue(r.Trigger), cleanValue(r.Outcome)
	r.Project, r.Harness = cleanString(r.Project), cleanString(r.Harness)
	for i, s := range r.Repos {
		r.Repos[i] = cleanString(s)
	}
	for _, p := range []*string{r.Reason, r.Change, r.LastReviewVerdict, r.ReviewLimit} {
		if p != nil {
			*p = cleanString(*p)
		}
	}
	for i, m := range r.Models {
		r.Models[i] = cleanString(m)
	}
}

// ShortID is an id as it reads next to its repository (o/r#101 in o/r is #101).
func ShortID(repo, id string) string {
	if repo != "" && strings.HasPrefix(id, repo+"#") {
		return id[len(repo):]
	}
	return id
}

func Text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		b, _ := json.Marshal(x)
		return string(b)
	default:
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(x)
		return strings.TrimSuffix(buf.String(), "\n")
	}
}

// RunStart is the run a ledger line starts (its run_started line), of repo when repo is given.
func RunStart(line []byte, repo string) (string, bool) {
	return RunStartOf(line, RunFilter{Repo: repo})
}

// RunStartOf is RunStart with f's runs only.
func RunStartOf(line []byte, f RunFilter) (string, bool) {
	if !bytes.Contains(line, []byte(`"run_started"`)) {
		return "", false
	}
	ev, ok := parseEvent(string(line))
	if !ok || ev.str("stage") != "run_started" || (!f.none() && !ev.matches(f)) {
		return "", false
	}
	return ev.str("run_id"), true
}

// matches: the line is f's run, by its repository or as one of its project's members (repos), or by its project.
func (e event) matches(f RunFilter) bool {
	if f.Project != "" {
		return strings.EqualFold(e.str("project"), f.Project)
	}
	if strings.EqualFold(e.str("repo"), f.Repo) {
		return true
	}
	list, _ := e["repos"].([]any)
	for _, v := range list {
		if s, ok := v.(string); ok && strings.EqualFold(s, f.Repo) {
			return true
		}
	}
	return false
}

// Of: r is a run of repo (any case), by its repository or as one of its project's members.
func (r RunSummary) Of(repo string) bool { return r.Matches(RunFilter{Repo: repo}) }

// Matches: r is f's run, by its repository or as one of its project's members, or by its project (any case).
func (r RunSummary) Matches(f RunFilter) bool {
	if f.Project != "" {
		return strings.EqualFold(r.Project, f.Project)
	}
	return slices.ContainsFunc(r.Repositories(), func(m string) bool { return strings.EqualFold(m, f.Repo) })
}

// StartedRunsOnly keeps the runs whose start a tail holds (one begun earlier would read as begun at its first line).
func StartedRunsOnly(tail []byte) []byte {
	lines := bytes.Split(tail, []byte("\n"))
	started := map[string]bool{}
	for _, line := range lines {
		if id, ok := RunStart(line, ""); ok {
			started[id] = true
		}
	}
	var out []byte
	for _, line := range lines {
		if ev, ok := parseEvent(string(line)); ok && started[ev.str("run_id")] {
			out = append(append(out, line...), '\n')
		}
	}
	return out
}
