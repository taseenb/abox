package history

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
)

// line: one ledger event of run (repo o/a, o/b for an odd run).
func line(run int, stage string) string {
	repo := "o/a"
	if run%2 == 1 {
		repo = "o/b"
	}
	return fmt.Sprintf(`{"ts":"2026-11-11T%02d:%02d:00Z","run_id":"r%02d","source":"github","thread":"%s#%d","repo":"%s","stage":%q,"pad":"%s"}`+"\n",
		10+run/60, run%60, run, repo, run, repo, stage, strings.Repeat("x", 60))
}

// ledgerOf writes runs 0..n-1 (started, finished) and a long run 99 started first and finished last.
func ledgerOf(t *testing.T, n int) (home, file string) {
	t.Helper()
	home = t.TempDir()
	file = filepath.Join(home, "runs.jsonl")
	var b strings.Builder
	b.WriteString(strings.Replace(line(0, "run_started"), `"r00"`, `"r99"`, 1))
	for i := 0; i < n; i++ {
		b.WriteString(line(i, "run_started"))
		b.WriteString(line(i, "run_finished"))
	}
	b.WriteString(strings.Replace(line(0, "run_finished"), `"r00"`, `"r99"`, 1))
	if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return home, file
}

func shortLedger(t *testing.T, block, limit int64) {
	t.Helper()
	b, l := box.LedgerBlock, box.LedgerLimit
	box.LedgerBlock, box.LedgerLimit = block, limit
	t.Cleanup(func() { box.LedgerBlock, box.LedgerLimit = b, l })
}

func runIDs(data []byte, repo ...string) []string {
	var out []string
	for _, r := range box.SummarizeOf(data, box.RunFilter{Repo: strings.Join(repo, "")}, time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)) {
		out = append(out, r.RunID)
	}
	return out
}

// -n N stops once N starts are read; a run begun before what was read is left out, not shown as begun later.
func TestHistoryReadsTheLedgerFromItsEndAndStopsEarly(t *testing.T) {
	shortLedger(t, 512, 1<<20)
	home, file := ledgerOf(t, 40) // about 14 KB
	data, cut, err := readLedger(home, file, 2, box.RunFilter{}, "")
	if err != nil || !cut || len(data) > 2048 {
		t.Fatalf("-n 2: %d bytes, cut %v, %v", len(data), cut, err)
	}
	if got := runIDs(data); strings.Join(got, ",") != "r38,r39" {
		t.Fatalf("-n 2: %v (r99 began before the tail)", got)
	}
	data, cut, err = readLedger(home, file, 2, box.RunFilter{Repo: "o/a"}, "")
	if got := runIDs(data, "o/a"); err != nil || !cut || strings.Join(got, ",") != "r36,r38" {
		t.Fatalf("-n 2 --repo o/a: %v %v %v", got, cut, err)
	}
	data, cut, err = readLedger(home, file, 0, box.RunFilter{}, "")
	if info, _ := os.Stat(file); err != nil || cut || int64(len(data)) != info.Size() || len(runIDs(data)) != 41 {
		t.Fatalf("-n 0 under the limit: whole file, %d runs, cut %v, %v", len(runIDs(data)), cut, err)
	}
}

// Past the limit what was read is shown with a warning; a run past it is not found, and the error says why.
func TestHistoryPastTheLimitShowsTheRecentRuns(t *testing.T) {
	shortLedger(t, 512, 4096)
	home, file := ledgerOf(t, 40)
	data, cut, err := readLedger(home, file, 0, box.RunFilter{}, "")
	got := runIDs(data)
	if err != nil || !cut || len(data) > 4096 || len(got) < 5 || got[len(got)-1] != "r39" || strings.Contains(strings.Join(got, ","), "r99") {
		t.Fatalf("-n 0 past the limit: %v cut %v %v", got, cut, err)
	}
}

// Refused with the file's name, never followed or waited on.
func TestHistoryRefusesALinkAFIFOAndADirectory(t *testing.T) {
	home, file := ledgerOf(t, 2)
	link := filepath.Join(home, "link.jsonl")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(home, "fifo.jsonl")
	if err := exec.Command("mkfifo", fifo).Run(); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{link: "is a symbolic link", fifo: "is not a regular file", home: "is not a regular file"} {
		if _, _, err := readLedger(home, path, 0, box.RunFilter{}, ""); err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", filepath.Base(path), err)
		}
	}
}
