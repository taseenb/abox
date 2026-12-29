package sys

import (
	"bytes"
	"io"
	"testing"
)

type flushed struct {
	bytes.Buffer
	flushes int
}

func (f *flushed) Flush() error { f.flushes++; return nil }

// A Detailed writer's own lines go to its output, its long lines (DetailsOf) to its details; any other writer is its own
// details; a Flush reaches the output.
func TestDetailedSplitsTheLongLines(t *testing.T) {
	var out flushed
	var details bytes.Buffer
	w := Detailed(&out, &details)
	_, _ = io.WriteString(w, "said\n")
	_, _ = io.WriteString(DetailsOf(w), "   wrote x\n")
	if out.String() != "said\n" || details.String() != "   wrote x\n" {
		t.Errorf("out %q, details %q", out.String(), details.String())
	}
	if f, ok := w.(interface{ Flush() error }); !ok || f.Flush() != nil || out.flushes != 1 {
		t.Errorf("a flush did not reach the output (%d)", out.flushes)
	}
	var plain bytes.Buffer
	if DetailsOf(&plain) != io.Writer(&plain) {
		t.Error("a plain writer is not its own details")
	}
	s := Session{Out: w}
	copied := s
	copied.Out = io.Discard // an Out replaced takes its long lines with it
	if DetailsOf(s.Out) != io.Writer(&details) || DetailsOf(copied.Out) != io.Discard {
		t.Error("a session's details do not follow its Out")
	}
}
