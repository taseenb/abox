package life

import (
	"bytes"
	"io"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Every life info helper writes its line to the details of a quiet command's output, and to the output itself
// otherwise; the installer's log carries its details (a quiet run's reach the log, not its output).
func TestTheInfoLinesAreTheDetailsOfAQuietCommand(t *testing.T) {
	for _, quiet := range []bool{false, true} {
		var out, details bytes.Buffer
		var w io.Writer = &out
		if quiet {
			w = sys.Detailed(&out, &details)
		}
		s := sys.Session{Out: w}
		box := &apply.Box{S: s}
		for name, info := range map[string]func(string, ...any){
			"install":     (&Install{out: w}).info,
			"upgrade":     (&Upgrade{S: s}).info,
			"uninstall":   (&Uninstall{S: s}).info,
			"backup":      (&BoxBackup{S: s}).info,
			"restore":     (&BoxRestore{S: s}).info,
			"account":     (&Account{Out: w}).info,
			"runtime":     (&Runtime{Box: box}).info,
			"adminconfig": (&AdminConfig{Box: box}).info,
		} {
			out.Reset()
			details.Reset()
			info("wrote %s", "x")
			got, other := &out, &details
			if quiet {
				got, other = &details, &out
			}
			if got.String() != "   wrote x\n" || other.Len() != 0 {
				t.Errorf("%s (quiet %v): out %q, details %q", name, quiet, out.String(), details.String())
			}
		}
	}
	// the installer's log carries its details: a quiet run's reach it, not its output
	var out, log bytes.Buffer
	in := &Install{S: sys.Session{Out: &out}, Progress: &progressLog{}, log: &log}
	in.output()
	in.info("wrote x")
	if out.Len() != 0 || log.String() != "   wrote x\n" {
		t.Errorf("after the log started: out %q, log %q", out.String(), log.String())
	}
}
