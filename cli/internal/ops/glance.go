package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/session"
)

func init() {
	// a client's page of many boxes follows it (abox web): never the box's own web, nor an extension's page
	register(&Op{Name: "box.glance", Root: true, NoPage: true, CLIOnly: true, Timeout: StreamTimeout, Decode: strict[NoArgs], Stream: streamed(glanceFollow)})
}

// glanceEvery: how often the box is read; agentd writes its state about as often as it has something to say.
var glanceEvery = 2 * time.Second

// glanceFollow says the box's glance, and again each time that it is another.
func glanceFollow(ctx context.Context, d Deps, _ NoArgs, emit func(any) error) error {
	tick := time.NewTicker(glanceEvery)
	defer tick.Stop()
	var said []byte
	for {
		now := glanceOf(d)
		line, err := json.Marshal(now)
		if err != nil {
			return err
		}
		if !bytes.Equal(line, said) {
			if err := emit(now); err != nil {
				return err
			}
			said = line
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

func glanceOf(d Deps) box.Glance {
	g := box.Glance{Standby: StandbySince(d.S.FS, d.P.Paused) != ""}
	if cfg := apply.ReadConfig(d.S.FS, d.P.ConfigDeployed); cfg != nil {
		for _, u := range cfg.UnitRows() {
			unit := box.GlanceUnit{Name: u.Name, Project: u.Project}
			for _, m := range u.Members {
				unit.Repos = append(unit.Repos, m.Repo.Slug)
			}
			g.Units = append(g.Units, unit)
		}
	}
	doc := ReadStatus(d.P)
	if doc == nil {
		g.Quiet, doc = true, &box.StatusDoc{}
	}
	for _, r := range doc.Runs {
		run := box.GlanceRun{ID: r.RunID, GlanceUnitRef: box.GlanceUnitRef{Repo: r.Repo, Project: r.Project}, Type: r.Type, Phase: r.Phase,
			Step: r.Step, Waiting: r.Waiting != nil, Started: r.StartedAt}
		for _, a := range r.Agents {
			run.Agents = append(run.Agents, box.GlanceAgent{Role: a.Agent, State: a.State})
		}
		g.Runs = append(g.Runs, run)
	}
	for _, q := range doc.Queue {
		g.Queue = append(g.Queue, box.GlanceUnitRef{Repo: q.Repo, Project: q.Project})
	}
	if spent, err := doc.SpendTodayUSD.Float64(); err == nil && doc.SpendDay == d.S.Now().UTC().Format(time.DateOnly) {
		g.TodayUSD = &spent
	}
	g.Sessions = glanceSessions(d)
	return g.Clean()
}

// glanceSessions: the person's open sessions, by the files that their openers leave (session.Tell), the oldest first.
func glanceSessions(d Deps) []box.GlanceSession {
	dir := box.SessionsDir(d.P.Root)
	entries, err := d.S.FS.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []box.GlanceSession
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var p session.Presence
		if data, err := d.S.FS.ReadFile(filepath.Join(dir, e.Name())); err != nil || json.Unmarshal(data, &p) != nil {
			continue
		}
		out = append(out, box.GlanceSession{Harness: p.Harness, GlanceUnitRef: box.GlanceUnitRef{Repo: p.Repo, Project: p.Project}, Started: p.StartedAt})
	}
	slices.SortFunc(out, func(a, b box.GlanceSession) int { return strings.Compare(a.Started, b.Started) })
	return out
}
