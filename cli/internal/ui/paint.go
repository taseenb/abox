// Package ui is abox's terminal kit: styles themed from look (the design tokens), static blocks (KV, Table, Section,
// key hints, Rule, Spread), progress (Steps: a spinner on a terminal, plain lines elsewhere, relayed to a client's terminal), and
// the interactive parts the pickers are built from (TextInput, List, Radio, Checklist, Confirm, Help), and Select and
// Form, which ask with them on a terminal. Every part renders at a given width, with or without colour, so a test
// reads it at fixed widths.
package ui

import (
	"image/color"
	"strconv"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/taseenb/abox/cli/internal/look"
	"github.com/taseenb/abox/cli/internal/render"
)

// Level is the terminal's colour: 24-bit, xterm 256, or none.
type Level int

const (
	LevelNone Level = iota
	Level256
	Level24
)

// LevelOf: a 16-colour terminal gets the 256-colour values, which the terminal brings down to its palette.
func LevelOf(p colorprofile.Profile) Level {
	switch p {
	case colorprofile.TrueColor:
		return Level24
	case colorprofile.ANSI256, colorprofile.ANSI:
		return Level256
	}
	return LevelNone
}

var colourKeys = []string{"TERM", "COLORTERM", "NO_COLOR", "CLICOLOR", "CLICOLOR_FORCE", "TERM_PROGRAM", "WT_SESSION", "TMUX",
	"GOOGLE_CLOUD_SHELL"}

// ProfileOf is the environment's colour profile, at least 256 colours when colour is on (render.ColorEnabled's rules:
// ABOX_COLOR, NO_COLOR, a dumb terminal).
func ProfileOf(getenv func(string) string) colorprofile.Profile {
	if !render.ColorEnabled(getenv, true) {
		return colorprofile.ASCII
	}
	var env []string
	for _, k := range colourKeys {
		if v := getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return max(colorprofile.Env(env), colorprofile.ANSI256)
}

// ThemeName is the theme of a command's lines: ABOX_THEME (light or dark), else the background COLORFGBG names, else
// dark. A line cannot ask the terminal.
func ThemeName(getenv func(string) string) string {
	switch t := getenv("ABOX_THEME"); t {
	case "light", "dark":
		return t
	}
	if fgbg := getenv("COLORFGBG"); fgbg != "" {
		bg := fgbg[strings.LastIndexByte(fgbg, ';')+1:]
		if bg == "7" || bg == "15" {
			return "light"
		}
	}
	return "dark"
}

var tokens = sync.OnceValues(look.Load)

// Theme is the named theme of the design tokens (dark when the name is unknown).
func Theme(name string) look.Theme {
	t, err := tokens()
	if err != nil {
		return look.Theme{Name: name}
	}
	th, err := t.Theme(name)
	if err != nil {
		th, _ = t.Theme("dark")
	}
	return th
}

// Paint colours text with a theme at a level. Level none still makes text bold; Plain writes no escape at all (a pipe,
// a file, NO_COLOR).
type Paint struct {
	Level Level
	Theme look.Theme
	Plain bool
	// ASCII: the locale is not UTF-8, so a drawing keeps to ASCII.
	ASCII bool
}

// PaintFor is the paint of a command's stream: a terminal with colour on gets the environment's level and theme;
// anything else is plain.
func PaintFor(getenv func(string) string, terminal bool) Paint {
	if !render.ColorEnabled(getenv, terminal) {
		return Paint{Plain: true, ASCII: ASCIIOnly(getenv)}
	}
	return Paint{Level: LevelOf(ProfileOf(getenv)), Theme: Theme(ThemeName(getenv)), ASCII: ASCIIOnly(getenv)}
}

// ASCIIOnly: the locale names an encoding other than UTF-8. With no locale at all (an ssh that sends none) the terminal
// is taken as UTF-8.
func ASCIIOnly(getenv func(string) string) bool {
	for _, k := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := strings.ToLower(getenv(k)); v != "" {
			return !strings.Contains(v, "utf-8") && !strings.Contains(v, "utf8")
		}
	}
	return false
}

func (p Paint) Colour(c look.OKLCH) color.Color {
	switch p.Level {
	case Level24:
		return lipgloss.Color(c.Hex())
	case Level256:
		return lipgloss.Color(strconv.Itoa(c.ANSI256()))
	}
	return nil
}

func (p Paint) Fg(c look.OKLCH, s string) string {
	if p.Plain || p.Level == LevelNone || s == "" {
		return s
	}
	return lipgloss.NewStyle().Foreground(p.Colour(c)).Render(s)
}

// Bold applies at every level, not on a Plain paint.
func (p Paint) Bold(s string) string {
	if p.Plain || s == "" {
		return s
	}
	return lipgloss.NewStyle().Bold(true).Render(s)
}

func (p Paint) Muted(s string) string  { return p.Fg(p.Theme.Muted, s) }
func (p Paint) Line(s string) string   { return p.Fg(p.Theme.Edge, s) }
func (p Paint) Accent(s string) string { return p.Fg(p.Theme.Focus, s) }

// Status colours s as st says: ok, warn, fail (or error), plan; anything else is plain.
func (p Paint) Status(st, s string) string {
	switch st {
	case "ok":
		return p.Fg(p.Theme.OK, s)
	case "warn":
		return p.Fg(p.Theme.Warn, s)
	case "fail", "error":
		return p.Fg(p.Theme.Error, s)
	case "plan":
		return p.Fg(p.Theme.Focus, s)
	}
	return s
}
