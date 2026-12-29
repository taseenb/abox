//go:build aboxtesthooks

package project_test

import (
	"context"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/opverb"
)

// fakeApply: the operations' config sync is fn for t (opverb's seam, behind the tag).
func fakeApply(t *testing.T, fn func(context.Context, *apply.Box, string) error) {
	t.Cleanup(opverb.SetApplyStep(fn))
}
