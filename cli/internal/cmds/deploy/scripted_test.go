package deploy

import (
	"context"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ui"
)

// scripted answers each form's fields in order (a Confirm "y" or "n", a Radio its option, a text), each field's label
// recorded; no answer left is a cancel (exit 130). A Check's refusal fails the test.
type scripted struct {
	t       *testing.T
	answers []string
	labels  []string
}

func (s *scripted) ask(_ context.Context, _ *cli.Env, _ string, fields ...ui.Field) error {
	for _, f := range fields {
		s.labels = append(s.labels, f.Label)
		if len(s.answers) == 0 {
			return &flow.ExitError{Code: 130, Err: ui.ErrCancelled}
		}
		a := s.answers[0]
		s.answers = s.answers[1:]
		switch {
		case f.Confirm != nil:
			*f.Confirm = a == "y"
		case f.Radio != nil:
			*f.Radio = a
		case f.TextInput != nil:
			if f.Check != nil {
				if err := f.Check(a); err != nil {
					s.t.Errorf("%s: %q refused: %v", f.Label, a, err)
				}
			}
			*f.TextInput = a
		}
	}
	return nil
}

func (s *scripted) asked(t *testing.T, want ...string) {
	t.Helper()
	if strings.Join(s.labels, "|") != strings.Join(want, "|") {
		t.Errorf("asked %q, want %q", s.labels, want)
	}
}

const fakeToken = "fake-gh-token-for-the-test"
