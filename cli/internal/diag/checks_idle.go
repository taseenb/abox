package diag

import (
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
)

// A harness's service starts on use and stops when idle: at rest, inactive while its socket listens, it is
// no problem, and the doctor asks it nothing (its socket would start it). Only systemd is asked.

// idle: unit is a harness's service at rest (apply.IdleOnUse).
func (d *Doctor) idle(unit string) bool { return apply.IdleOnUse(d.ctx, d.s.Runner, d.s.FS, d.p, unit) }

// runningWords: the units-active row, the units at rest named.
func runningWords(idle []string) string {
	switch len(idle) {
	case 0:
		return "running"
	case 1:
		return "running; " + idle[0] + " is " + apply.IdleWords
	}
	return "running; " + strings.Join(idle, ", ") + " are " + apply.IdleWords
}

// startedWords: the sockets doctor --fix started, after sep; none: "".
func startedWords(sockets []string, sep string) string {
	if len(sockets) == 0 {
		return ""
	}
	return sep + strings.Join(sockets, ", ") + " started"
}
