package extflow

import (
	"maps"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/ext"
)

// provides: the contracts m provides, sorted; nil with none (which extension provides what).
func provides(m *ext.Manifest) []string {
	if len(m.Provides) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(m.Provides))
}

// ProvidesWord is the contracts it provides, comma-joined; "-" with none.
func (x Entry) ProvidesWord() string {
	if len(x.Provides) == 0 {
		return "-"
	}
	return strings.Join(x.Provides, ",")
}

// hasData: m declares a data hook (data.backup or data.restore), so ext backup and ext restore work on it.
func hasData(m *ext.Manifest) bool {
	return m.Data != nil && (m.Data.Backup != "" || m.Data.Restore != "")
}
