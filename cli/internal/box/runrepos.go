package box

import "slices"

// Repositories: the run's repositories, its origin first (repos ?? [repo]; none when the run names no repository).
func (r RunSummary) Repositories() []string {
	var out []string
	if s, ok := r.Repo.(string); ok && s != "" {
		out = append(out, s)
	}
	for _, m := range r.Repos {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}
