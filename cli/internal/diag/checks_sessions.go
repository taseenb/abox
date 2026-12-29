package diag

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The person's sessions in the doctor: today's spend from the audit, beside the runs', and the scratch
// cleanup's timer.

const (
	// auditFile is ops.AuditFile in the logs directory: diag cannot import ops, which imports it.
	auditFile = "admin.jsonl"
	// auditReadMax: the doctor reads at most the audit's last 4 MiB (the audit list's own bound).
	auditReadMax = 4 << 20
	// sessionOpenOp is the audit's line of an ended session, with its cost_usd.
	sessionOpenOp = "session.open"
)

// sessionSpendToday sums cost_usd of today's (UTC) session.open lines in the audit's last 4 MiB. A missing or
// unreadable file, or no such line, is 0. A line that is not JSON, or a cost that is not a number, counts nothing.
func (d *Doctor) sessionSpendToday() float64 {
	return SessionSpendToday(d.s.FS, d.p.LogDir, d.s.Now(), func(string) bool { return true })
}

// SessionSpendToday is sessionSpendToday of the sessions whose harness (their line's, "" when it says none) keep says.
func SessionSpendToday(files sys.FS, logDir string, now time.Time, keep func(harness string) bool) float64 {
	path := filepath.Join(logDir, auditFile)
	info, err := files.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return 0
	}
	f, err := files.Open(path)
	if err != nil {
		return 0
	}
	defer func() { _ = f.Close() }()
	offset := max(info.Size()-auditReadMax, 0)
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return 0
	}
	data, err := io.ReadAll(io.LimitReader(f, auditReadMax))
	if err != nil {
		return 0
	}
	if offset > 0 { // the first line read is a part of one
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
	}
	today := now.UTC().Format("2006-01-02")
	total := 0.0
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		if !bytes.Contains(line, []byte(sessionOpenOp)) {
			continue
		}
		var e struct {
			TS   string                     `json:"ts"`
			Op   string                     `json:"op"`
			Args map[string]json.RawMessage `json:"args"`
		}
		if json.Unmarshal(line, &e) != nil || e.Op != sessionOpenOp || !strings.HasPrefix(e.TS, today) {
			continue
		}
		var harness string
		if json.Unmarshal(e.Args["harness"], &harness) != nil {
			harness = ""
		}
		if !keep(harness) {
			continue
		}
		cost := strings.Trim(string(e.Args["cost_usd"]), `"`)
		if v, err := strconv.ParseFloat(cost, 64); err == nil && v > 0 {
			total += v
		}
	}
	return total
}

// checkScratch: the scratch cleanup's timer is there, enabled and active, on a box that records the person's account.
func (d *Doctor) checkScratch() {
	if m := d.manifestInfo(); !m.exists || !m.valid || m.in.DevAccount.Name == "" {
		return // no person's account: its own line says so
	}
	unit := box.ScratchTimerUnit
	if !isRegular(d.s.FS, filepath.Join(d.p.Systemd, unit)) {
		d.warn("scratch cleanup", unit+" is missing, so old files in the person's scratch folders stay. Run sudo abox upgrade to install it again")
		return
	}
	if sys.Systemctl(d.ctx, d.s.Runner, "is-enabled", "--quiet", unit) != nil || sys.Systemctl(d.ctx, d.s.Runner, "is-active", "--quiet", unit) != nil {
		d.warn("scratch cleanup", unit+" is not enabled and active, so old files in the person's scratch folders stay. Run sudo systemctl enable --now "+unit+" to start it")
		return
	}
	d.ok("scratch cleanup", unit+" is enabled and active")
}

// sessionSpendAlone: with no runs' figure (agentd down, or no status yet), the sessions' spend of the day on its own,
// from the audit, when they spent any.
func (d *Doctor) sessionSpendAlone() {
	if sessions := d.sessionSpendToday(); sessions > 0 {
		d.ok("budget", render.USD(sessions)+" spent today (UTC) by sessions, with no runs' spend reported by agentd")
	}
}
