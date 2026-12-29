//go:build aboxtesthooks

package box_test

import (
	"sort"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
)

func pathScenarios() map[string]map[string]string {
	noUser := map[string]string{"ABOX_USER": "parity-no-such-user"}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range noUser {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	return map[string]map[string]string{
		"defaults":     noUser,
		"a root":       with(map[string]string{"ABOX_ROOT": "/tmp/r"}),
		"empty values": with(map[string]string{"ABOX_ROOT": "", "ABOX_ETC": "", "ABOX_WEB_PORT": ""}),
		"the account":  with(map[string]string{"ABOX_GROUP": "g", "ABOX_UID_NUM": "1234", "ABOX_HOME": "/h/me"}),
		"many overrides": with(map[string]string{
			"ABOX_ROOT": "/tmp/r", "ABOX_ETC": "/x/etc", "ABOX_TREE": "/x/tree", "ABOX_STATE_DIR": "/x/state",
			"ABOX_WEB_PORT": "50000", "ABOX_HARNESS_PORT": "50001", "NODE_VERSION": "99.0.0",
			"ABOX_BIN": "/evil/bin",
		}),
	}
}

// Every path under several environments (testdata/golden/paths.txt; -update rewrites it).
func TestThePathsAreTheirGolden(t *testing.T) {
	scenarios := pathScenarios()
	names := make([]string, 0, len(scenarios))
	for name := range scenarios {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		vars := scenarios[name]
		p, err := box.PathsFromEnv(func(k string) string { return vars[k] }, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b.WriteString("== " + name + "\n" + p.Assignments())
	}
	clitest.Golden(t, "paths.txt", b.String())
}
