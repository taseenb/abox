package ui

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TextInput is one line of text with a cursor: typing inserts; ←/→, Home/End (Ctrl-A/E) and Alt-←/→ (Ctrl-←/→,
// Alt-B/F) move; Backspace and Delete erase; Ctrl-W and Alt-Backspace erase the word before the cursor, Alt-D the
// word after, Ctrl-U the line before it, Ctrl-K the line after. Mask shows each character as • (a secret).
type TextInput struct {
	Prompt      string
	Placeholder string
	Mask        bool
	Paint       Paint
	value       []rune
	pos         int
}

func (t *TextInput) Value() string { return string(t.value) }

// SetValue replaces the text, the cursor at its end.
func (t *TextInput) SetValue(s string) {
	t.value = []rune(clean(s))
	t.pos = len(t.value)
}

// Update takes a key press or a paste (inserted at the cursor, its controls and line breaks dropped): true when it moved
// the cursor or changed the text.
func (t *TextInput) Update(msg tea.Msg) bool {
	if p, ok := msg.(tea.PasteMsg); ok {
		add := []rune(clean(p.Content))
		t.value = append(t.value[:t.pos], append(add, t.value[t.pos:]...)...)
		t.pos += len(add)
		return len(add) > 0
	}
	k, ok := keyOf(msg)
	if !ok {
		return false
	}
	before, at := string(t.value), t.pos
	switch k.String() {
	case "left", "ctrl+b":
		t.pos = max(t.pos-1, 0)
	case "right", "ctrl+f":
		t.pos = min(t.pos+1, len(t.value))
	case "home", "ctrl+a":
		t.pos = 0
	case "end", "ctrl+e":
		t.pos = len(t.value)
	case "alt+left", "ctrl+left", "alt+b":
		t.pos = t.wordStart()
	case "alt+right", "ctrl+right", "alt+f":
		t.pos = t.wordEnd()
	case "backspace", "ctrl+h":
		if t.pos > 0 {
			t.value = append(t.value[:t.pos-1], t.value[t.pos:]...)
			t.pos--
		}
	case "delete", "ctrl+d":
		if t.pos < len(t.value) {
			t.value = append(t.value[:t.pos], t.value[t.pos+1:]...)
		}
	case "ctrl+w", "alt+backspace":
		from := t.wordStart()
		t.value = append(t.value[:from], t.value[t.pos:]...)
		t.pos = from
	case "alt+d", "alt+delete":
		to := t.wordEnd()
		t.value = append(t.value[:t.pos], t.value[to:]...)
	case "ctrl+u":
		t.value = t.value[t.pos:]
		t.pos = 0
	case "ctrl+k":
		t.value = t.value[:t.pos]
	default:
		text := clean(k.Text)
		if text == "" || k.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
			return false
		}
		add := []rune(text)
		t.value = append(t.value[:t.pos], append(add, t.value[t.pos:]...)...)
		t.pos += len(add)
	}
	return string(t.value) != before || t.pos != at
}

// clean keeps printable text: no control character, no line break.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return -1
		}
		return r
	}, s)
}

func (t *TextInput) wordStart() int {
	i := t.pos
	for i > 0 && t.value[i-1] == ' ' {
		i--
	}
	for i > 0 && t.value[i-1] != ' ' {
		i--
	}
	return i
}

func (t *TextInput) wordEnd() int {
	i := t.pos
	for i < len(t.value) && t.value[i] == ' ' {
		i++
	}
	for i < len(t.value) && t.value[i] != ' ' {
		i++
	}
	return i
}

// View: the prompt, the text with the cursor (▌) in it, scrolled so the cursor shows; the placeholder muted when empty.
func (t *TextInput) View(width int) string {
	prompt := t.Paint.Bold(t.Prompt)
	cursor := t.Paint.Accent("▌")
	if len(t.value) == 0 {
		return Cut(prompt+cursor+t.Paint.Muted(t.Placeholder), width)
	}
	shown := t.value
	if t.Mask {
		shown = []rune(strings.Repeat("•", len(t.value)))
	}
	before, after := string(shown[:t.pos]), string(shown[t.pos:])
	if width > 0 {
		room := width - ansi.StringWidth(t.Prompt) - 1
		if room < 2 {
			return Cut(prompt+before+cursor+after, width)
		}
		// the text after the cursor keeps up to a third of the room; the text before it is cut from its start
		keep := room - min(ansi.StringWidth(after), room/3)
		if ansi.StringWidth(before) > keep {
			before = "…" + ansi.TruncateLeft(before, ansi.StringWidth(before)-keep+1, "")
		}
		after = Cut(after, room-ansi.StringWidth(before))
	}
	return Cut(prompt+before+cursor+after, width)
}
