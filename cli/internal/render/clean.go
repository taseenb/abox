package render

import "strings"

// Clean makes box text safe to draw in a terminal UI: Safe's rules, plus bidirectional controls (which reorder what
// follows) and U+2028/U+2029 become "?", and non-UTF-8 bytes become U+FFFD so width is measurable.
func Clean(text string) string {
	safe := Safe(strings.ToValidUTF8(text, "�"))
	if !strings.ContainsFunc(safe, InvisibleControl) {
		return safe
	}
	return strings.Map(func(r rune) rune {
		if InvisibleControl(r) {
			return '?'
		}
		return r
	}, safe)
}

func Line(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' {
			return ' '
		}
		return r
	}, Clean(text))
}

// InvisibleControl: a bidirectional control or U+2028/U+2029, which Clean draws as "?" (they reorder what follows).
func InvisibleControl(r rune) bool {
	switch {
	case r == 0x061c, r == 0x200e, r == 0x200f, r == 0x2028, r == 0x2029:
		return true
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}
