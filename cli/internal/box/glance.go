package box

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"time"
)

// Glance is what a box says of itself for the page of many boxes: names, states and counts. No title, link,
// path or branch, and no run's cost. The client reads it as data from outside (ReadGlance).
type Glance struct {
	Standby bool `json:"standby,omitempty"`
	// Quiet: agentd has written no state, or not one this abox reads.
	Quiet    bool            `json:"quiet,omitempty"`
	Units    []GlanceUnit    `json:"units"`
	Runs     []GlanceRun     `json:"runs"`
	Sessions []GlanceSession `json:"sessions"`
	Queue    []GlanceUnitRef `json:"queue"`
	// TodayUSD is the day's spend in all; nil when agentd has not said it.
	TodayUSD *float64 `json:"today_usd,omitempty"`
}

// GlanceUnit is a configured project, or a repository in none.
type GlanceUnit struct {
	Name    string   `json:"name"`
	Project bool     `json:"project,omitempty"`
	Repos   []string `json:"repos"`
}

// GlanceUnitRef is a repository, and its project when it is in one.
type GlanceUnitRef struct {
	Repo    string `json:"repo,omitempty"`
	Project string `json:"project,omitempty"`
}

type GlanceRun struct {
	ID string `json:"id"`
	GlanceUnitRef
	Type    string        `json:"type,omitempty"`
	Phase   string        `json:"phase"`
	Step    string        `json:"step,omitempty"`
	Waiting bool          `json:"waiting,omitempty"`
	Started string        `json:"started_at,omitempty"`
	Agents  []GlanceAgent `json:"agents"`
}

type GlanceAgent struct {
	Role  string `json:"role"`
	State string `json:"state"`
}

type GlanceSession struct {
	Harness string `json:"harness"`
	GlanceUnitRef
	Started string `json:"started_at"`
}

// GlanceMax bounds one answer; the lists have limits of their own.
const (
	GlanceMax      = 64 << 10
	glanceUnits    = 64
	glanceRepos    = 32
	glanceRuns     = 16
	glanceSessions = 8
	glanceQueue    = 16
	glanceAgents   = 16
)

var (
	glanceRepo = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)
	glanceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,63}$`)
	glanceWord = regexp.MustCompile(`^[a-z][a-z _-]{0,31}$`)
	glanceID   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$`)
)

// ReadGlance is a box's answer as the client takes it: known fields only, and of those only what has the form of a name,
// a state or a time. What has not is left out. An error is an answer that is not one at all.
func ReadGlance(data []byte) (Glance, error) {
	if len(data) > GlanceMax {
		return Glance{}, errors.New("the box's answer is too long")
	}
	var g Glance
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&g); err != nil {
		return Glance{}, errors.New("the box's answer is not one this abox reads")
	}
	return g.Clean(), nil
}

// Clean is g within its limits and forms, its lists never nil. The box cleans what it says, and the client what it hears.
func (g Glance) Clean() Glance {
	out := Glance{Standby: g.Standby, Quiet: g.Quiet}
	out.Units = kept(g.Units, glanceUnits, func(u GlanceUnit) (GlanceUnit, bool) {
		u.Repos = kept(u.Repos, glanceRepos, func(r string) (string, bool) { return r, glanceRepo.MatchString(r) })
		return u, glanceName.MatchString(u.Name) || (!u.Project && glanceRepo.MatchString(u.Name))
	})
	out.Runs = kept(g.Runs, glanceRuns, func(r GlanceRun) (GlanceRun, bool) {
		if !glanceWord.MatchString(r.Type) {
			r.Type = ""
		}
		if !glanceWord.MatchString(r.Step) {
			r.Step = ""
		}
		r.Started = glanceTime(r.Started)
		r.Agents = kept(r.Agents, glanceAgents, func(a GlanceAgent) (GlanceAgent, bool) {
			return a, glanceWord.MatchString(a.Role) && slices.Contains([]string{"active", "idle", "done"}, a.State)
		})
		return r, glanceID.MatchString(r.ID) && glanceWord.MatchString(r.Phase) && r.Repo != "" && r.valid()
	})
	out.Sessions = kept(g.Sessions, glanceSessions, func(s GlanceSession) (GlanceSession, bool) {
		s.Started = glanceTime(s.Started)
		return s, glanceName.MatchString(s.Harness) && s.Started != "" && s.valid()
	})
	out.Queue = kept(g.Queue, glanceQueue, func(q GlanceUnitRef) (GlanceUnitRef, bool) { return q, q.Repo != "" && q.valid() })
	if g.TodayUSD != nil && *g.TodayUSD >= 0 && *g.TodayUSD < 1e6 {
		out.TodayUSD = g.TodayUSD
	}
	return out
}

func (u GlanceUnitRef) valid() bool {
	return (u.Repo != "" || u.Project != "") && (u.Repo == "" || glanceRepo.MatchString(u.Repo)) && (u.Project == "" || glanceName.MatchString(u.Project))
}

func glanceTime(at string) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func kept[T any](all []T, most int, keep func(T) (T, bool)) []T {
	out := []T{}
	for _, one := range all {
		if len(out) == most {
			break
		}
		if one, ok := keep(one); ok {
			out = append(out, one)
		}
	}
	return out
}
