package ops

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

const (
	runA = "20261117100000000-0123abcd" // blocked, the target of a retry
	runB = "20261117110000000-4567ef01" // in flight
	runC = "20261117120000000-89abcdef" // a later run of runA's issue
)

// thread is GitHub's: the repository and the issue's number.
func thread(repo string, issue int) string { return fmt.Sprintf("%s#%d", repo, issue) }

func inFlight(run, repo string, issue int) string {
	b, _ := json.Marshal(map[string]any{"run_id": run, "source": "github", "thread": thread(repo, issue), "repo": repo, "phase": "building"})
	return string(b)
}

func event(run, ts, stage, repo string, issue int, extra map[string]any) string {
	m := map[string]any{"run_id": run, "ts": ts, "stage": stage, "source": "github", "thread": thread(repo, issue), "repo": repo}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// shortLedger makes the ledger's block and limit small for a test.
func shortLedger(t *testing.T) {
	t.Helper()
	b, l := box.LedgerBlock, box.LedgerLimit
	box.LedgerBlock, box.LedgerLimit = 256, 4096
	t.Cleanup(func() { box.LedgerBlock, box.LedgerLimit = b, l })
}
