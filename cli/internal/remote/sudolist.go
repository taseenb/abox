package remote

import (
	"context"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

// sudoListMarker separates the resolved command (sudo -n -ll's short form) from the whole long listing.
const sudoListMarker = "--abox-sudo-listing--"

// probe asks sudo, running nothing, whether the exact command needs a password: 0 no, exitNeedsPassword yes, else the
// probe failed. direct: the answer came from sudo's listing, so the run script does not probe again.
func (x *Executor) probe(ctx context.Context, s sys.Session, req Request, dest Dest, words []string) (code int, direct bool, diag string, err error) {
	command := remoteCommand(append([]string{"sh", "-c", req.scripts().probe, "sh"}, words...)...)
	code, out, diag, err := x.attempt(ctx, s, Request{Box: req.Box, Unattended: req.Unattended, Mode: ModeCapture}, dest, false, true, command, nil)
	if err != nil || code != exitAskListing {
		return code, false, diag, err
	}
	if sudoListAllowsWithoutPassword(string(out)) {
		return 0, true, diag, nil
	}
	return exitNeedsPassword, false, diag, nil
}

// sudoListAllowsWithoutPassword answers true only when the last sudoers entry matching the command (the last match
// wins) runs as root or ALL with `!authenticate`. A command matches as ALL, the same path and words, the path alone, or
// words ending in `*`. Any other form in a later entry is unknown, and unknown asks: both wrong answers are safe (a
// wrong "no password" fails in `sudo -n`; a wrong "ask" checks a password and never passes it on).
func sudoListAllowsWithoutPassword(out string) bool {
	head, listing, ok := strings.Cut(out, sudoListMarker+"\n")
	head = strings.TrimSpace(head)
	if !ok || head == "" || strings.Contains(head, "\n") {
		return false
	}
	verdict := 0 // 0 unknown or no match, 1 no password, -1 a password
	for _, e := range sudoEntries(listing) {
		applies := e.runsAsRoot()
		if applies == 0 {
			verdict = 0
			continue
		}
		if applies < 0 {
			continue
		}
		for _, c := range e.commands {
			switch sudoCommandMatches(c, head) {
			case 1:
				verdict = -1
				if e.noAuth {
					verdict = 1
				}
			case 0:
				verdict = 0
			}
		}
	}
	return verdict == 1
}

type sudoEntry struct {
	runAs    string
	users    bool // a RunAsUsers line was listed
	groups   bool // a RunAsGroups line was listed
	noAuth   bool
	commands []string
}

// sudoEntries splits a long listing into its `Sudoers entry` blocks; lines outside them are skipped.
func sudoEntries(listing string) []sudoEntry {
	var entries []sudoEntry
	var cur *sudoEntry
	inCommands := false
	for _, line := range strings.Split(listing, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Sudoers entry"):
			entries = append(entries, sudoEntry{runAs: "root"})
			cur, inCommands = &entries[len(entries)-1], false
		case cur == nil || trimmed == "":
			if trimmed == "" {
				cur, inCommands = nil, false
			}
		case strings.HasPrefix(line, "\t") && inCommands:
			cur.commands = append(cur.commands, trimmed)
		case strings.HasPrefix(trimmed, "RunAsUsers:"):
			cur.runAs = strings.TrimSpace(strings.TrimPrefix(trimmed, "RunAsUsers:"))
			cur.users = true
		case strings.HasPrefix(trimmed, "RunAsGroups:"):
			cur.groups = true
		case strings.HasPrefix(trimmed, "Options:"):
			for _, o := range strings.Split(strings.TrimPrefix(trimmed, "Options:"), ",") {
				if strings.TrimSpace(o) == "!authenticate" {
					cur.noAuth = true
				}
			}
		case trimmed == "Commands:":
			inCommands = true
		default:
			inCommands = false
		}
	}
	return entries
}

// runsAsRoot: 1 when the entry runs the command as root, -1 when only other users, 0 when unsure. Any `!` or a
// groups-only entry (`(:grp)`, read differently by implementations) answers 0, never 1.
func (e sudoEntry) runsAsRoot() int {
	if strings.Contains(e.runAs, "!") || e.groups && !e.users {
		return 0
	}
	verdict := -1
	for _, u := range strings.Split(e.runAs, ",") {
		switch u = strings.TrimSpace(u); {
		case u == "root" || u == "ALL":
			return 1
		case u == "" || strings.ContainsAny(u, "%+!#:") || strings.ToUpper(u) == u:
			verdict = 0
		}
	}
	return verdict
}

// sudoCommandMatches: 1 when the entry's command matches cmd, -1 when it surely does not, 0 when it cannot tell.
func sudoCommandMatches(entry, cmd string) int {
	if entry == "ALL" {
		return 1
	}
	if !strings.HasPrefix(entry, "/") || strings.HasPrefix(entry, "!") {
		return 0
	}
	path, _, _ := strings.Cut(cmd, " ")
	if prefix, star := strings.CutSuffix(entry, "*"); star {
		if !strings.Contains(prefix, " ") || strings.ContainsAny(prefix, "*?[]\\") {
			return 0
		}
		return bool2match(strings.HasPrefix(cmd, prefix))
	}
	if strings.ContainsAny(entry, "*?[]\\\"") {
		return 0
	}
	if !strings.Contains(entry, " ") {
		return bool2match(entry == path)
	}
	return bool2match(entry == cmd)
}

func bool2match(b bool) int {
	if b {
		return 1
	}
	return -1
}
