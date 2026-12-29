package look

// Test-only helpers (the dead-code guard: no production code reaches them).

func (c OKLCH) inGamut() bool {
	for _, v := range c.linear() {
		if v < -0.0005 || v > 1.0005 {
			return false
		}
	}
	return true
}

func (t Theme) colours() map[string]OKLCH {
	return map[string]OKLCH{"bg": t.BG, "surface": t.Surface, "raised": t.Raised, "line": t.Line, "edge": t.Edge,
		"ink": t.Ink, "muted": t.Muted, "focus": t.Focus, "ok": t.OK, "warn": t.Warn, "error": t.Error}
}
