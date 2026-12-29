package ext

import (
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// Dev: the extensions' agents.path and agents.env as the person's account resolves them, merged as Agents merges the
// agents'.
func (s State) Dev() (path []string, env map[string]string) {
	return s.merged(func(r Resources) *AgentsState { return r.Dev })
}

// DevEnviron: the environment of a command the person runs as their account (HOME, USER, PATH: the extensions' folders,
// then the core's, as the agents' units have them; then the extensions' variables, sorted). Nothing in it is the
// agents' (no toolchain the agents can write is on the person's PATH).
func DevEnviron(s State, dev box.DevAccount, tree string) []string {
	path, env := s.Dev()
	out := []string{"HOME=" + dev.Home, "USER=" + dev.User, "PATH=" + strings.Join(append(path, CorePath(tree)...), ":")}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+env[k])
	}
	return out
}
