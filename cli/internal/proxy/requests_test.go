package proxy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

func rowsIn(t *testing.T, file string) []requestRow {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Requests []requestRow }
	if err := json.Unmarshal(data, &doc); err != nil || doc.Requests == nil {
		t.Fatalf("%v: %s", err, data)
	}
	return doc.Requests
}

func TestRequestsAreCountedByTheMinute(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, box.ProxyRequestsName)
	now := time.Date(2026, 12, 26, 10, 0, 5, 0, time.UTC)
	r := requestsIn(sys.OSFS{NoSync: true}, dir, func() time.Time { return now })
	if rows := rowsIn(t, file); len(rows) != 0 {
		t.Fatalf("a proxy with no request yet says there is none: %v", rows)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("the web server reads it: %v %v", info, err)
	}
	r.add("API_KEY", "api.example.com")
	r.add("API_KEY", "api.example.com")
	now = now.Add(time.Minute)
	r.add("API_KEY", "api.example.com")
	r.flush()
	want := []requestRow{{"API_KEY", "api.example.com", "2026-12-26T10:00:00Z", 2}, {"API_KEY", "api.example.com", "2026-12-26T10:01:00Z", 1}}
	if rows := rowsIn(t, file); len(rows) != 2 || rows[0] != want[0] || rows[1] != want[1] {
		t.Fatalf("got %v, want %v", rows, want)
	}
	now = now.Add(requestsKept)
	for i := range requestsMax + 5 {
		r.add("API_KEY", strings.Repeat("a", i+1)+".example.com")
	}
	r.flush()
	if rows := rowsIn(t, file); len(rows) != requestsMax || rows[0].Minute != "2026-12-26T10:11:00Z" {
		t.Fatalf("the last minutes only, %d at most: %d, first %v", requestsMax, len(rows), rows[0])
	}
	(*requests)(nil).add("A", "b") // no directory, nothing said
	if requestsIn(sys.OSFS{NoSync: true}, "", time.Now) != nil {
		t.Fatal("no directory: nothing to write to")
	}
}

// Nobody asks for anything any more: what was asked goes from the file all the same.
func TestOldRequestsGoWithNoNewOne(t *testing.T) {
	wrote := make(chan string, 99)
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	asked := 0
	r := &requests{look: time.Millisecond, rows: []requestRow{{Secret: "A", Host: "b.example.com", Minute: at.Format(time.RFC3339), Count: 1}},
		now:   func() time.Time { asked++; return at.Add(time.Duration(asked-1) * (requestsKept + time.Minute)) },
		write: func(data []byte) { wrote <- string(data) }}
	r.flush()
	for n, want := range []bool{true, false} {
		select {
		case data := <-wrote:
			if strings.Contains(data, "b.example.com") != want {
				t.Fatalf("write %d: %s", n+1, data)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("write %d never came", n+1)
		}
	}
}
