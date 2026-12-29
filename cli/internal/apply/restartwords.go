package apply

import (
	"slices"
	"strings"
)

// UnitWords is what an apply restarted and reloaded, as a step's line says it: each unit by its short name
// (abox-agentd.service: agentd), "a and b restarted, agentd reloaded"; a unit both reloaded and restarted counts as
// restarted; "nothing to restart" when none.
func UnitWords(restarted, reloaded []string) string {
	r := shortNames(restarted, nil)
	l := shortNames(reloaded, r)
	var parts []string
	if len(r) > 0 {
		parts = append(parts, andList(r)+" restarted")
	}
	if len(l) > 0 {
		parts = append(parts, andList(l)+" reloaded")
	}
	if len(parts) == 0 {
		return "nothing to restart"
	}
	return strings.Join(parts, ", ")
}

// shortNames: units by their short names, each once, none of skip.
func shortNames(units, skip []string) []string {
	var names []string
	for _, u := range units {
		n := strings.TrimPrefix(u, "abox-")
		if i := strings.LastIndexByte(n, '.'); i > 0 {
			n = n[:i]
		}
		if !slices.Contains(names, n) && !slices.Contains(skip, n) {
			names = append(names, n)
		}
	}
	return names
}

func andList(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
