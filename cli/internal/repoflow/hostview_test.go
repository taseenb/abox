package repoflow_test

import (
	"context"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// A box with no repo host says so in one plain sentence and its fix (not "the box has no repo host ... is").
func TestTheHostViewWithNoRepoHostIsOneSentence(t *testing.T) {
	root := t.TempDir()
	h := clitest.New(map[string]string{"ABOX_ROOT": root})
	_, err := repoflow.HostView(context.Background(), &h.Env.Env, box.Paths{Root: root})
	want := "this box has no repo host. Run sudo abox ext add ID to add one" // no catalog here: nothing to name
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
}
