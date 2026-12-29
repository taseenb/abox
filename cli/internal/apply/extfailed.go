package apply

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ExtensionFailure is one extension whose change failed in the extensions' step.
type ExtensionFailure struct {
	ID  string
	Err error
}

// ExtensionsFailed is the extensions' step that converged each planned change on its own and collected the failures:
// the core still settles for the configuration (skills, the agents' units, SettleCore) and the apply then fails with
// it. A failure that must stop the apply before the core settles (the active harness's, one under an upgrade, a
// signal) is a plain error instead.
type ExtensionsFailed struct {
	Failures []ExtensionFailure
}

// Error names each failed extension, why, and its way out (its own line), in the plan's order.
func (f *ExtensionsFailed) Error() string {
	lines := make([]string, 0, len(f.Failures))
	for _, x := range f.Failures {
		lines = append(lines, fmt.Sprintf("extension %s: %v\nRun sudo abox ext status %s to see why, or sudo abox ext remove %s to remove it.",
			x.ID, x.Err, x.ID, x.ID))
	}
	return strings.Join(lines, "\n")
}

// joinFailed: a's failures then b's, an extension once (its first failure); nil when neither has one.
func joinFailed(a, b *ExtensionsFailed) *ExtensionsFailed {
	out := &ExtensionsFailed{}
	for _, f := range []*ExtensionsFailed{a, b} {
		if f == nil {
			continue
		}
		for _, x := range f.Failures {
			if !slices.Contains(out.IDs(), x.ID) {
				out.Failures = append(out.Failures, x)
			}
		}
	}
	if len(out.Failures) == 0 {
		return nil
	}
	return out
}

// IDs lists the failed extensions in the plan's order.
func (f *ExtensionsFailed) IDs() []string {
	ids := make([]string, 0, len(f.Failures))
	for _, x := range f.Failures {
		ids = append(ids, x.ID)
	}
	return ids
}

// NotAppliedWords: a failed apply's step line. When only extensions failed, the core applied the configuration.
func NotAppliedWords(err error, extensionsFailed []string) string {
	var f *ExtensionsFailed
	if errors.As(err, &f) {
		extensionsFailed = f.IDs()
	}
	if len(extensionsFailed) == 0 {
		return "The configuration was not applied"
	}
	if len(extensionsFailed) == 1 {
		return "The configuration was applied, but extension " + extensionsFailed[0] + " failed"
	}
	return "The configuration was applied, but extensions " + strings.Join(extensionsFailed, ", ") + " failed"
}

// FailedIDs: the extensions an apply's error names as failed (ExtensionsFailed), nil for any other error.
func FailedIDs(err error) []string {
	var f *ExtensionsFailed
	if errors.As(err, &f) {
		return f.IDs()
	}
	return nil
}
