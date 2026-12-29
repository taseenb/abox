//go:build aboxtesthooks

package main

import (
	"io"
	"os"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/cmds/testhooks"
)

func registerTestHooks(reg *cli.Registry) {
	reg.Add(testhooks.Commands()...)
}

// testEnv: ABOX_TEST_PEER_UNIT names the caller's unit instead of SO_PEERCRED (the web e2e test); a release reads the
// peer.
func testEnv(env *cli.Env) {
	if unit := os.Getenv("ABOX_TEST_PEER_UNIT"); unit != "" {
		env.PeerUnit = func(io.Reader) (string, error) { return unit, nil }
	}
}

// sudoAgentOn: the test build starts no sudo agent unless a test asks (ABOX_TEST_SUDO_AGENT=1): a suite's typed
// passwords must not outlive it in a process of the developer's.
func sudoAgentOn() bool { return os.Getenv("ABOX_TEST_SUDO_AGENT") == "1" }
