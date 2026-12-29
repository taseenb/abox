//go:build aboxtesthooks

package creds

import (
	"context"
	"errors"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/flow"
)

// An unknown suite operation is a usage error (exit 2, the usage).
func TestASuiteOpSpeaksTheVerbsRules(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	ctx := context.Background()
	for _, c := range [][2]string{{"secrets", "nope"}, {"secrets", "recover"}, {"secrets", "acquire-app"}, {"models", "nope"}, {"keys", "status"}} {
		var usage *flow.UsageError
		if err := SuiteOp(ctx, &h.Env.Env, c[0], c[1], nil); !errors.As(err, &usage) {
			t.Errorf("internal %s %s: %v, want a usage error", c[0], c[1], err)
		}
	}
}
