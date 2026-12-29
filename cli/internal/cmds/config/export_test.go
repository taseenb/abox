package config

import (
	"context"

	"github.com/taseenb/abox/cli/internal/apply"
)

// SetApplyStep replaces config.write's apply for a test; the returned func restores it.
func SetApplyStep(f func(ctx context.Context, b *apply.Box, source string) error) func() {
	saved := applyStep
	applyStep = f
	return func() { applyStep = saved }
}
