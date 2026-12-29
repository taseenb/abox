package prompts

import (
	"context"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
)

// SetApply replaces engine.ApplyLocked for a test; the returned func restores it.
func SetApply(f func(ctx context.Context, b *apply.Box, source string) error) (restore func()) {
	old := applyLocked
	applyLocked = f
	return func() { applyLocked = old }
}

// BackupNote is a backup's line in the choice of `prompts restore NAME`.
func BackupNote(b adminfiles.Backup) string { return backupNote(b) }
