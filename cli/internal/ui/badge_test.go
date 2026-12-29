package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// abox version's badge is look's art in the ink: the outline and the solid in it. With no colour it is the same rows.
func TestTheBadgeIsTheArtInTheInk(t *testing.T) {
	for _, c := range []struct {
		name string
		p    Paint
		want string
	}{
		{"24-bit", Paint{Level: Level24, Theme: Theme("dark")}, "38;2;245;245;245"},
		{"no colour", Paint{Level: LevelNone, Theme: Theme("dark")}, ""},
		{"plain", Paint{Plain: true}, ""},
	} {
		rows, ok := c.p.BadgeRows()
		got := strings.Join(rows, "\n")
		if !ok || ansi.Strip(got) != " ╱▔▔▔╲ \n▕ ▐█▌ ▏\n ╲▁▁▁╱ " || !strings.Contains(got, c.want) {
			t.Errorf("%s: %v %q", c.name, ok, got)
		}
	}
}
