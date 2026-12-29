//go:build aboxtesthooks

package ext

import (
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
)

// The release harness set's load validates the release manifests, so that validation must never ask the set: its reader
// holds its lock across the load and would wait forever. A fresh process's first read, bounded.
func TestTheHarnessSetsLoadNeverAsksTheSet(t *testing.T) {
	box.ForgetHarnessSets()
	done := make(chan []string, 1)
	go func() { done <- box.HarnessIDs() }()
	select {
	case ids := <-done:
		box.ForgetHarnessSets()
		if len(ids) == 0 {
			t.Fatal("the release's harness set is empty")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("box.HarnessIDs did not return in 20 s: the set's load asks the set (a deadlock; the set's lock stays held)")
	}
}
