//go:build !aboxtesthooks

package project_test

import (
	"context"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
)

// fakeApply: the release build has no seam (these tests run with the tag).
func fakeApply(*testing.T, func(context.Context, *apply.Box, string) error) {}
