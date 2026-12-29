package apply

import (
	"errors"
	"fmt"
	"testing"
)

// A failed apply's step line is true for the new rule: only extensions failed, so the core applied the configuration.
func TestTheFailedStepSaysWhatWasApplied(t *testing.T) {
	failed := fmt.Errorf("apply: %w", memoryFails(nil))
	for _, c := range []struct {
		err    error
		remote []string
		want   string
	}{
		{errors.New("the harness refused it"), nil, "The configuration was not applied"},
		{failed, nil, "The configuration was applied, but extension memory failed"},
		{errors.New("over the wire"), []string{"memory", "hindsight"}, "The configuration was applied, but extensions memory, hindsight failed"},
	} {
		if got := NotAppliedWords(c.err, c.remote); got != c.want {
			t.Errorf("%v %v: %q, want %q", c.err, c.remote, got, c.want)
		}
	}
	if ids := FailedIDs(failed); len(ids) != 1 || ids[0] != "memory" {
		t.Errorf("failed ids: %v", ids)
	}
}
