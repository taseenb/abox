package diag

import (
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
)

// checkProjects: the deployed configuration's projects and their members; no line when there is none. Their structure
// is checkConfig's (Validate).
func (d *Doctor) checkProjects() {
	if !d.deployedInfo().exists {
		return
	}
	c := d.deployedConfig()
	if len(c.Projects) == 0 {
		return
	}
	parts := make([]string, 0, len(c.Projects))
	for _, p := range c.Projects {
		parts = append(parts, fmt.Sprintf("%s (%s)", p.Name, countOf(len(p.Repos), "repository", "repositories")))
	}
	d.ok("projects", countOf(len(c.Projects), "project", "projects")+": "+strings.Join(parts, ", "))
	provider, unreached, hint := d.unreached()
	for _, p := range c.Projects {
		for _, m := range p.Repos {
			for _, r := range c.Repos {
				if r.Slug != "" && strings.EqualFold(r.Slug, m) && !r.Enabled() {
					d.warn("project "+p.Name, fmt.Sprintf("%s is disabled, so the box does not work on it. "+
						"Run sudo abox repos set %s --enabled true to enable it, or sudo abox project set %s --remove %s",
						r.Slug, r.Slug, p.Name, r.Slug))
				}
			}
			if unreached[strings.ToLower(m)] {
				title := apply.HostTitle(d.s.FS, d.p, provider)
				d.fail("project "+p.Name, fmt.Sprintf("the box's %s access does not reach %s%s", title, m, hint))
			}
		}
	}
}

// unreached: the repositories out of the box's reach and the repo host that said so, from this run's probe (its rows
// show why), else from the last one recorded (then the hint runs the doctor that shows why).
func (d *Doctor) unreached() (provider string, out map[string]bool, hint string) {
	if d.host != nil {
		return d.host.h.Provider, d.host.unreached, ""
	}
	out = map[string]bool{}
	for name, r := range apply.ReadProbes(d.s.FS, d.p).Probes {
		if found := apply.Unreached(r); len(found) > 0 {
			provider = name
			for slug := range found {
				out[slug] = true
			}
		}
	}
	return provider, out, ". Run sudo abox doctor to see why"
}

// countOf: n and the noun, singular for one.
func countOf(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
