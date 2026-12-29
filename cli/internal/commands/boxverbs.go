package commands

import (
	"fmt"

	"github.com/taseenb/abox/cli/internal/cli"
)

// boxVerbs: the box commands, in help's order.
var boxVerbs = []string{"status", "doctor", "run", "backup", "restore", "export", "uninstall", "purge-retained"}

// registerBoxVerbs adds the box verbs in help's order, skipping verbs with no command; others are a bug.
func registerBoxVerbs(reg *cli.Registry, native ...*cli.Command) {
	ported := map[string]*cli.Command{}
	for _, c := range native {
		ported[c.Name()] = c
	}
	for _, v := range boxVerbs {
		if c, ok := ported[v]; ok {
			reg.Add(c)
			delete(ported, v)
		}
	}
	for name := range ported {
		panic(fmt.Sprintf("%q is not a box verb", name))
	}
}
