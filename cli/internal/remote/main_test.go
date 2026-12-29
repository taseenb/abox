package remote

import (
	"os"
	"testing"
)

// TestMain: a test that reaches the sudo agent's start without its own Exe would run this binary as the agent, and the
// binary would run every test again, start the agent again, and so on (a mutant did). Started that way, it exits.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "sudo-agent" {
		os.Exit(5)
	}
	os.Exit(m.Run())
}
