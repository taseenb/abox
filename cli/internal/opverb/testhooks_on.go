//go:build aboxtesthooks

package opverb

import (
	"context"

	"github.com/taseenb/abox/cli/internal/apply"
)

// SetApplyStep replaces the operations' config sync for a test; the returned func restores it.
func SetApplyStep(fn func(ctx context.Context, b *apply.Box, source string) error) (restore func()) {
	saved := applyStep
	applyStep = fn
	return func() { applyStep = saved }
}
