package project

import (
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// Shown: show's answer: the project as list gives it; Deployed, whether the box's deployed configuration holds it as
// configured (the web's badge, the same check; absent when that file could not be read); Limits, the sentence when a
// member's own max_parallel_runs differs from the project's, which replaces it.
type Shown struct {
	*repoflow.ProjectEntry
	Deployed *bool  `json:"deployed,omitempty"`
	Limits   string `json:"limits,omitempty"`
}

func shownOf(entry *repoflow.ProjectEntry, mine *box.Config, deployed *box.Config) *Shown {
	s := &Shown{ProjectEntry: entry}
	p, ok := mine.ProjectNamed(entry.Name)
	if !ok {
		return s
	}
	if deployed != nil {
		held := ops.SameProject(p, deployed)
		s.Deployed = &held
	}
	s.Limits = limitsOf(p, mine)
	return s
}

// limitsOf: "shop runs one task at a time (acme/web ran up to 4)." when a member's own limit differs from the
// project's (1 when it has none, as the runner reads it); "" when none does.
func limitsOf(p box.Project, c *box.Config) string {
	limit := 1
	if n, ok := p.MaxParallelRuns.Int(); ok && n > 0 {
		limit = n
	}
	var own []string
	for _, r := range c.Repos {
		if !slicesHasFold(p.Repos, r.Slug) || r.MaxParallelRuns == "" {
			continue
		}
		if n, ok := r.MaxParallelRuns.Int(); ok && n != limit {
			own = append(own, fmt.Sprintf("%s ran up to %d", r.Slug, n))
		}
	}
	if len(own) == 0 {
		return ""
	}
	runs := "one task at a time"
	if limit > 1 {
		runs = fmt.Sprintf("up to %d tasks at a time", limit)
	}
	return fmt.Sprintf("%s runs %s (%s).", p.Name, runs, strings.Join(own, ", "))
}

func slicesHasFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func (s *Shown) Human(w io.Writer, r *render.Renderer) {
	s.ProjectEntry.Human(w, r)
	if s.Limits != "" {
		fmt.Fprintf(w, "  %s\n", render.Safe(s.Limits))
	}
	if s.Deployed != nil && !*s.Deployed {
		fmt.Fprintf(w, "  not applied yet. Run %sproject set %s --yes to apply it.\n", render.BoxHint, render.Safe(s.Name))
	}
}
