package ui

import tea "charm.land/bubbletea/v2"

// The interactive parts are Bubble Tea components: a screen's model holds them, hands them its key presses (Update
// says whether the part took the key) and lays out their View(width) strings. None starts a command of its own: a
// spinner's frame (Spin) advances on the screen's own tick.

// SpinnerFrame is the spinner's glyph at frame n.
func SpinnerFrame(n int) string { return spinner[(n%len(spinner)+len(spinner))%len(spinner)] }

func keyOf(msg tea.Msg) (tea.KeyPressMsg, bool) {
	k, ok := msg.(tea.KeyPressMsg)
	return k, ok
}
