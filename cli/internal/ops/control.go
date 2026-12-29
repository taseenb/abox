package ops

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The runs' facts the task ops and the pickers read: agentd's status (the runs in flight) and its ledger's tail.

const (
	statusLimit = 1 << 20
	// ledgerSlack: ledger lines are in about time order, so a read back to a time ends this much before it.
	ledgerSlack = time.Minute
)

// runIDPattern is agentd's run id (newRunID): the start time to the millisecond, then 8 hex digits.
var runIDPattern = regexp.MustCompile(`^[0-9]{17}-[0-9a-f]{8}$`)

// shortRunPattern: a run id's last 8 hex digits, as comments and the web show it.
var shortRunPattern = regexp.MustCompile(`^[0-9a-f]{8}$`)

// IsRunID: s has the form of agentd's run id.
func IsRunID(s string) bool { return runIDPattern.MatchString(s) }

// IsShortRun: s has the form of a run id's last 8 hex digits.
func IsShortRun(s string) bool { return shortRunPattern.MatchString(s) }

func checkRunID(run string) error {
	if !runIDPattern.MatchString(run) {
		return BadRequest("RUN is not a run id: 17 digits, a dash and 8 hex digits, or its last 8 hex digits. Run abox history to list them")
	}
	return nil
}

// ResolveRun: arg as a full run id. A full id passes as is; a short one (8 hex digits) is the one of ids that ends
// -SHORT, refused when none or several do. agentd is only ever sent the full id.
func ResolveRun(arg string, ids []string) (string, error) {
	if IsRunID(arg) {
		return arg, nil
	}
	if !IsShortRun(arg) {
		return "", checkRunID(arg)
	}
	var matches []string
	for _, id := range ids {
		if IsRunID(id) && strings.HasSuffix(id, "-"+arg) && !slices.Contains(matches, id) {
			matches = append(matches, id)
		}
	}
	switch len(matches) {
	case 0:
		return "", Refused("no run ends with %s", arg)
	case 1:
		return matches[0], nil
	}
	return "", Refused("%s matches %d runs: %s. Name the full id", arg, len(matches), strings.Join(matches, ", "))
}

// readAgentdFile reads through the service account's home as root: never a link out of it, a regular file only.
func readAgentdFile(d Deps, name string, limit int64) ([]byte, error) {
	home, err := sys.OpenHome(d.P.Home, -1, -1)
	if err != nil {
		return nil, err
	}
	defer func() { _ = home.Close() }()
	return home.ReadRegularLimit(box.AgentdStateFile(d.P, name), limit)
}

func readLedgerSince(d Deps, since time.Time) ([]byte, error) {
	home, err := sys.OpenHome(d.P.Home, -1, -1)
	if err != nil {
		return nil, err
	}
	defer func() { _ = home.Close() }()
	cutoff := since.Add(-ledgerSlack)
	return home.ReadRegularTail(box.LedgerFile(d.P), box.LedgerBlock, box.LedgerLimit, func(block []byte) bool {
		return olderLine(block, cutoff)
	})
}

// olderLine: the block's first and last pieces may be parts of lines, and are not read.
func olderLine(block []byte, t time.Time) bool {
	start := bytes.IndexByte(block, '\n')
	end := bytes.LastIndexByte(block, '\n')
	if start < 0 || end <= start {
		return false
	}
	for _, line := range bytes.Split(block[start+1:end], []byte("\n")) {
		var ev struct {
			TS string `json:"ts"`
		}
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		if ts, err := time.Parse(time.RFC3339Nano, ev.TS); err == nil {
			return ts.Before(t)
		}
	}
	return false
}
