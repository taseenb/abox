//go:build !aboxtesthooks

package main

import "github.com/taseenb/abox/cli/internal/cli"

func registerTestHooks(*cli.Registry) {}

func testEnv(*cli.Env) {}

// sudoAgentOn: a release remembers typed sudo passwords in the sudo agent (sudo_remember, ABOX_SUDO_REMEMBER).
func sudoAgentOn() bool { return true }
