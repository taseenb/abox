package ui

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// answers is a form's answers' places, with their defaults.
type answers struct {
	provider string
	recall   bool
	bank     string
	key      string
	tools    []string
}

func lowercase(s string) error {
	if s == "" || strings.ToLower(s) != s {
		return errors.New("a bank's name is lower-case letters")
	}
	return nil
}

// settings: one field of each kind (a Radio, a Confirm, a TextInput with a check, a secret one, a Checklist).
func settings(a *answers) []Field {
	return []Field{
		{Label: "Provider", Options: []string{"anthropic", "openai", "deepseek"}, Radio: &a.provider},
		{Label: "Recall on every run", Confirm: &a.recall},
		{Label: "Memory bank", TextInput: &a.bank, Placeholder: "a bank's name", Check: lowercase},
		{Label: "API key", TextInput: &a.key, Secret: true},
		{Label: "Tools", Options: []string{"recall", "retain", "reflect"}, Checklist: &a.tools},
	}
}

func defaults() *answers {
	return &answers{provider: "openai", recall: true, bank: "agents", key: "sk-secret", tools: []string{"recall"}}
}

func newSettings(t *testing.T, a *answers, p Paint) *formModel {
	t.Helper()
	m, err := newForm("Settings of hindsight", settings(a), p)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Each field drawn open, at 100 columns, from the defaults; a check's words under its field; the record once done;
// nothing once cancelled.
func TestFormScreens(t *testing.T) {
	var got strings.Builder
	m := newSettings(t, defaults(), plain)
	state := func(name string) { got.WriteString("=== " + name + "\n" + m.screen() + "\n") }
	state("radio")
	keysTo(m, "tab")
	state("confirm")
	keysTo(m, "enter")
	state("text input")
	keysTo(m, "ctrl+w", `"Bank"`, "enter")
	state("text input refused")
	keysTo(m, "ctrl+w", `"bank"`)
	state("text input mended")
	keysTo(m, "enter")
	state("secret")
	keysTo(m, "tab")
	state("checklist")
	if !keysTo(m, "enter") || !m.done {
		t.Fatal("the last enter did not end the form")
	}
	state("done")
	c := newSettings(t, defaults(), plain)
	if !keysTo(c, "tab", "esc") || !c.cancelled || c.screen() != "" {
		t.Errorf("esc: %v %q", c.cancelled, c.screen())
	}
	got.WriteString("=== cancelled\n" + c.screen() + "\n")
	golden(t, "form.txt", got.String())
	if s := m.screen(); strings.Contains(s, "sk-secret") || strings.Contains(s, "•") {
		t.Errorf("the record shows the secret:\n%s", s)
	}
	each(t, func(t *testing.T, width int, p Paint) {
		a := defaults()
		a.bank = strings.Repeat("b", 120)
		m, err := newForm(strings.Repeat("Settings ", 15), []Field{
			{Label: strings.Repeat("label ", 10), Options: []string{strings.Repeat("o", 90)}, Radio: &a.provider},
			{Label: strings.Repeat("question ", 10), Confirm: &a.recall},
			{Label: "Tools", Options: []string{strings.Repeat("t", 90)}, Checklist: &a.tools},
			{Label: "Memory bank", TextInput: &a.bank, Check: func(string) error { return errors.New(strings.Repeat("wrong ", 30)) }},
		}, p)
		if err != nil {
			t.Fatal(err)
		}
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		// each field open in turn, then the text's refusal
		for _, keys := range [][]string{nil, {"enter"}, {"enter"}, {"enter"}, {"enter"}} {
			keysTo(m, keys...)
			fits(t, "form", strings.Split(m.screen(), "\n"), width)
			escapes(t, "form", m.screen(), p)
		}
	})
}

// The keys: Enter and Tab move on, Shift+Tab back (not before the first); y and n answer a Confirm and move on; a
// refused text keeps the keys; only the last Enter ends the form.
func TestFormKeys(t *testing.T) {
	m := newSettings(t, defaults(), plain)
	keysTo(m, "shift+tab", "down", "tab")
	if m.at != 1 || m.parts[0].radio.Selected() != 2 {
		t.Fatalf("at %d, radio %d", m.at, m.parts[0].radio.Selected())
	}
	keysTo(m, "n")
	if m.at != 2 || m.parts[1].confirm.YesFocused() {
		t.Fatalf("n: at %d", m.at)
	}
	keysTo(m, "shift+tab", "left", "enter")
	if m.at != 2 || !m.parts[1].confirm.YesFocused() {
		t.Fatalf("←: at %d", m.at)
	}
	keysTo(m, "ctrl+u", "tab")
	if m.at != 2 || m.parts[2].problem != "a bank's name is lower-case letters" {
		t.Fatalf("an empty bank: at %d, %q", m.at, m.parts[2].problem)
	}
	keysTo(m, `"y"`)
	if m.parts[2].problem != "" || m.parts[2].text.Value() != "y" || m.at != 2 {
		t.Fatalf("typed y: %q %q", m.parts[2].problem, m.parts[2].text.Value())
	}
	keysTo(m, "enter", "tab", "space", "down", "space", "tab")
	if m.at != 4 || m.done {
		t.Fatalf("tab on the last field: at %d, done %v", m.at, m.done)
	}
	if !keysTo(m, "enter") || !m.done {
		t.Fatal("the last enter")
	}
	if got := m.parts[4].list.Checked(); !slices.Equal(got, []int{1}) {
		t.Errorf("ticked %v", got)
	}
}

// Form on a terminal writes each answer to its field; cancelled, it writes none; without a terminal it reads and draws
// nothing; a field with no answer's place, two, or no options is refused before anything is asked.
func TestFormRuns(t *testing.T) {
	a := defaults()
	var out bytes.Buffer
	// provider kept, recall no, the bank renamed, the key kept, recall unticked and retain ticked
	typed := "\r" + "n" + "\x17memories\t" + "\r" + " \x1b[B \r"
	if err := Form(bounded(t), onTerm(typed, &out), "Settings of hindsight", settings(a)); err != nil || out.Len() == 0 {
		t.Fatalf("%v (%d bytes drawn)", err, out.Len())
	}
	want := answers{provider: "openai", recall: false, bank: "memories", key: "sk-secret", tools: []string{"retain"}}
	if a.provider != want.provider || a.recall != want.recall || a.bank != want.bank || a.key != want.key || !slices.Equal(a.tools, want.tools) {
		t.Errorf("answers %+v, want %+v", *a, want)
	}
	for _, typed := range []string{"\x03", "\r\x1b"} {
		a := defaults()
		if err := Form(bounded(t), onTerm(typed, &bytes.Buffer{}), "Settings", settings(a)); !errors.Is(err, ErrCancelled) {
			t.Errorf("%q: %v", typed, err)
		}
		if a.provider != "openai" || !a.recall || a.bank != "agents" || !slices.Equal(a.tools, []string{"recall"}) {
			t.Errorf("%q: cancelled, the answers changed: %+v", typed, *a)
		}
	}
	in := &untouched{}
	var drawn bytes.Buffer
	if err := Form(bounded(t), Term{In: in, Out: &drawn}, "Settings", settings(defaults())); !errors.Is(err, ErrNoTerminal) || in.read || drawn.Len() != 0 {
		t.Errorf("no terminal: %v, read %v, drew %q", err, in.read, drawn.String())
	}
	if err := Form(bounded(t), Term{In: in, Out: &drawn, Terminal: true}, "Settings", nil); err != nil || in.read || drawn.Len() != 0 {
		t.Errorf("no field: %v", err)
	}
	s, yes := "", false
	for _, f := range []Field{{Label: "none"}, {Label: "two", TextInput: &s, Confirm: &yes}, {Label: "no options", Radio: &s},
		{Label: "no options", Checklist: &[]string{}}} {
		err := Form(bounded(t), Term{In: in, Out: &drawn, Terminal: true}, "Settings", []Field{f})
		if err == nil || errors.Is(err, ErrNoTerminal) || !strings.Contains(err.Error(), f.Label) || in.read || drawn.Len() != 0 {
			t.Errorf("%s: %v", f.Label, err)
		}
	}
}

// A secret shows as • while typed, and a Radio's unknown default chooses the first option.
func TestFormSecretAndDefaults(t *testing.T) {
	key, provider := "sk-123", "nobody"
	m, err := newForm("Key", []Field{{Label: "API key", TextInput: &key, Secret: true},
		{Label: "Provider", Options: []string{"anthropic", "openai"}, Radio: &provider}}, plain)
	if err != nil {
		t.Fatal(err)
	}
	if s := m.screen(); !strings.Contains(s, "  API key   ••••••▌") || strings.Contains(s, "sk-") {
		t.Errorf("the secret:\n%s", s)
	}
	if m.parts[1].radio.Selected() != 0 {
		t.Errorf("an unknown default: %d", m.parts[1].radio.Selected())
	}
}

// A paste (bracketed: one tea.PasteMsg) lands at the cursor of the field with the keys, its line breaks and controls
// dropped; a field that takes no text ignores it.
func TestFormTakesAPaste(t *testing.T) {
	key, name, provider := "", "ab", "anthropic"
	m, err := newForm("Key", []Field{{Label: "Provider", Options: []string{"anthropic", "openai"}, Radio: &provider},
		{Label: "API key", TextInput: &key, Secret: true}, {Label: "Name", TextInput: &name, Check: lowercase}}, plain)
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.PasteMsg{Content: "sk-PASTED"})
	if m.parts[0].radio.Selected() != 0 {
		t.Error("a paste moved the radio")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.PasteMsg{Content: "sk-ant-\x1b[31m1234\r\n"})
	if got := m.parts[1].text.Value(); got != "sk-ant-[31m1234" {
		t.Errorf("the secret field: %q", got)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	m.Update(tea.PasteMsg{Content: "XY"})
	if got := m.parts[2].text.Value(); got != "aXYb" {
		t.Errorf("at the cursor: %q", got)
	}
}
