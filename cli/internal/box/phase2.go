package box

import "path/filepath"

// Phase2Paths say the box was wired; a tree with none is unwired staging the doctor must not judge as broken.
func Phase2Paths(p Paths) []string {
	return []string{
		filepath.Join(p.Systemd, "abox-agentd.service"),
		filepath.Join(p.Systemd, "abox-web.service"),
	}
}

func Phase2Present(p Paths, exists func(string) bool) bool {
	for _, path := range Phase2Paths(p) {
		if exists(path) {
			return true
		}
	}
	return false
}
