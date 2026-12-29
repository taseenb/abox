//go:build aboxtesthooks

package testhooks

import (
	"errors"
	"fmt"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
)

// An already-said error ends quietly: 1 after its words, 130 after Ctrl-C at a question.
func TestAStepThatSaidWhyExitsQuietly(t *testing.T) {
	for _, c := range []struct {
		err  error
		code int
	}{
		{apply.ErrSaid, 1},
		{fmt.Errorf("start: %w", apply.ErrSaid), 1},
		{sys.ErrInterrupted, 130},
		{fmt.Errorf("smoke test: %w", sys.ErrInterrupted), 130},
	} {
		var exit *flow.ExitError
		if got := failed(c.err); !errors.As(got, &exit) || exit.Code != c.code || exit.Err != nil {
			t.Errorf("%v: got %v, want a silent exit %d", c.err, got, c.code)
		}
	}
	var exit *flow.ExitError
	if got := failed(errors.New("disk full")); errors.As(got, &exit) && exit.Err == nil {
		t.Errorf("an error not yet said was made silent: %v", got)
	}
}
