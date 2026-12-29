package repos

import (
	"context"
	"strconv"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// warnProjectLimits: a project member's own max_parallel_runs does nothing, since its project's applies: `repos set` on
// it warns and names the project's command. Its time limit counts only while the project has none, and so do its
// plan_first and handoff_tokens on the project's tasks, flags or form.
func warnProjectLimits(ctx context.Context, e *cli.Env, slug string, f box.RepoFields) {
	_, a, err := repoflow.Start(ctx, &e.Env, "")
	if err != nil {
		return
	}
	doc, err := repoflow.ReadAdmin(&e.Env, a.File)
	if err != nil {
		return
	}
	p, ok := box.ConfigFrom(doc).ProjectOf(slug)
	if !ok {
		return
	}
	flag, n := "", 0
	switch {
	case f.MaxParallelRuns != nil && *f.MaxParallelRuns > 0:
		flag, n = "--max-parallel-runs", *f.MaxParallelRuns
	case f.TimeoutMin != nil && *f.TimeoutMin > 0 && p.OwnTimeoutMin() != "":
		flag, n = "--timeout-min", *f.TimeoutMin
	}
	if flag != "" {
		e.Warnf("%s is in the project %s, so its limits are the project's. Run %sproject set %s %s %d to change them.",
			render.Safe(slug), render.Safe(p.Name), render.BoxHint, render.Safe(p.Name), flag, n)
	}
	wins := func(key, value string) {
		e.Warnf("%s is in the project %s, whose %s (%s) wins over its own on the project's tasks.", render.Safe(slug), render.Safe(p.Name),
			key, render.Safe(value))
	}
	if on := p.PlanFirst(); on != nil && f.PlanFirst != nil && *f.PlanFirst != box.ToggleDefault {
		wins("plan_first", strconv.FormatBool(*on))
	}
	if p.HandoffTokens != "" && f.HandoffTokens != nil && *f.HandoffTokens > 0 {
		wins("handoff_tokens", string(p.HandoffTokens))
	}
}
