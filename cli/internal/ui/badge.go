package ui

import (
	"github.com/taseenb/abox/cli/internal/look"
)

// BadgeRows paints the badge's three rows (look's art: a hexagon's outline with a solid in it) in the ink, for
// `abox version`; false when the embedded art does not parse.
func (p Paint) BadgeRows() ([]string, bool) {
	art, err := look.LoadArt()
	if err != nil {
		return nil, false
	}
	out := make([]string, len(art.Badge.Rows))
	for i, row := range art.Badge.Rows {
		out[i] = p.Accent(row)
	}
	return out, true
}
