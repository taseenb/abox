package ui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// golden compares got with testdata/golden/NAME; ABOX_GOLDEN_UPDATE=1 writes it. The file is noted as read for
// tests/stale-artifacts.test.sh (ABOX_GOLDEN_SEEN).
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	if list := os.Getenv("ABOX_GOLDEN_SEEN"); list != "" {
		abs, err := filepath.Abs(path)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(list, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.WriteString(abs + "\n")
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (ABOX_GOLDEN_UPDATE=1 writes it)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs (ABOX_GOLDEN_UPDATE=1 writes it)\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

// keysTo hands m the key presses of words (press's, and shift+tab), and says whether the last one quit.
func keysTo(m tea.Model, words ...string) (quit bool) {
	for _, w := range words {
		msgs := press(w)
		if w == "shift+tab" {
			msgs = []tea.Msg{tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}}
		}
		for _, k := range msgs {
			var cmd tea.Cmd
			_, cmd = m.Update(k)
			quit = false
			if cmd != nil {
				_, quit = cmd().(tea.QuitMsg)
			}
		}
	}
	return quit
}

// untouched is a terminal's input that must not be read.
type untouched struct{ read bool }

func (u *untouched) Read([]byte) (int, error) {
	u.read = true
	return 0, io.EOF
}

// onTerm: a terminal whose keys are typed (all at once, then the input ends), its drawing in out.
func onTerm(typed string, out *bytes.Buffer) Term {
	return Term{In: strings.NewReader(typed), Out: out, Terminal: true}
}

// bounded: a context that ends a program a bug would leave waiting.
func bounded(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), hangBound)
	t.Cleanup(cancel)
	return ctx
}

func extensions() []Item {
	return []Item{
		{Name: "hindsight", Note: "long-term memory for the agents"},
		{Name: "mise", Note: "tool versions per repository"},
		{Name: "docker", Note: "a Docker engine for the agents' containers"},
	}
}

// The select list: ↑/↓ move, Enter chooses and leaves its record, Esc cancels and leaves nothing; more items than
// rows scroll and say how many there are, under the filter's line; typing filters; the another row takes a typed name.
func TestSelectScreens(t *testing.T) {
	var got strings.Builder
	state := func(name string, m *selectModel) {
		got.WriteString("=== " + name + "\n" + m.screen() + "\n")
	}
	m := newSelect("Which extension?", extensions(), nil, plain)
	state("asking", m)
	if keysTo(m, "down", "down", "up") || m.list.Selected() != 1 {
		t.Fatalf("moved to %d", m.list.Selected())
	}
	state("moved", m)
	if !keysTo(m, "enter") || !m.done {
		t.Fatal("enter did not choose")
	}
	state("chosen", m)
	if m.screen() != "Which extension?  mise" {
		t.Errorf("the record: %q", m.screen())
	}
	for _, key := range []string{"esc", "ctrl+c"} {
		m := newSelect("Which extension?", extensions(), nil, plain)
		if !keysTo(m, "down", key) || !m.cancelled || m.done || m.screen() != "" {
			t.Errorf("%s: cancelled %v, screen %q", key, m.cancelled, m.screen())
		}
		if key == "esc" {
			state("cancelled", m)
		}
	}
	var many []Item
	for _, c := range "abcdefghijkl" {
		many = append(many, Item{Name: "extension-" + string(c)})
	}
	long := newSelect("Which extension?", many, nil, plain)
	keysTo(long, "end")
	state("twelve, at the last", long)
	if strings.Count(long.screen(), "\n") != 14 || !strings.Contains(long.screen(), "▸ extension-l") ||
		!strings.Contains(long.screen(), "  12 in all") {
		t.Errorf("scrolled:\n%s", long.screen())
	}
	// typing filters (any case), Backspace widens; a filter that keeps nothing says so and Enter chooses nothing
	keysTo(long, `"K"`)
	state("twelve, filtered", long)
	if long.list.Selected() != 0 || long.chosen() != 10 || !strings.Contains(long.screen(), "  1 of 12") {
		t.Errorf("filtered:\n%s", long.screen())
	}
	if keysTo(long, `"zz"`, "enter") || long.done {
		t.Errorf("nothing matches, yet enter chose:\n%s", long.screen())
	}
	state("nothing matches", long)
	keysTo(long, "backspace", "backspace", "backspace")
	if len(long.shown) != 12 || strings.Contains(long.screen(), " of 12") {
		t.Errorf("widened:\n%s", long.screen())
	}
	keysTo(long, `"ext"`, "ctrl+u")
	if len(long.shown) != 12 {
		t.Errorf("ctrl+u kept a filter: %d", len(long.shown))
	}
	// the another row: last whatever the filter keeps; chosen, a text input with the filter's text, checked on Enter
	repo := Another{Note: "type its owner/name", Label: "owner/name", Placeholder: "acme/api", Check: func(s string) error {
		if !strings.Contains(s, "/") {
			return errors.New("owner/name")
		}
		return nil
	}}
	other := newSelect("Which repository?", []Item{{Name: "acme/api", Note: "public"}, {Name: "acme/web", Note: "private"}}, &repo, plain)
	state("another, asking", other)
	keysTo(other, `"zed"`)
	state("another, filtered", other)
	if keysTo(other, "enter") || other.typing == nil || other.typing.Value() != "zed" {
		t.Fatalf("the another row did not open:\n%s", other.screen())
	}
	keysTo(other, "enter")
	state("another, refused", other)
	if other.done || !strings.Contains(other.screen(), "✗ owner/name") {
		t.Errorf("refused:\n%s", other.screen())
	}
	if !keysTo(other, `"/far-away"`, "enter") || !other.done || other.problem != "" || other.typed() != "zed/far-away" {
		t.Fatalf("typed: %q %q", other.typed(), other.problem)
	}
	state("another, chosen", other)
	if other.screen() != "Which repository?  zed/far-away" {
		t.Errorf("the record: %q", other.screen())
	}
	golden(t, "select.txt", got.String())
	each(t, func(t *testing.T, width int, p Paint) {
		items := append(extensions(), Item{Name: strings.Repeat("n", 70), Note: strings.Repeat("note ", 20)})
		m := newSelect(strings.Repeat("Which one? ", 12), items, &Another{Note: strings.Repeat("note ", 30), Label: strings.Repeat("l", 120)}, p)
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		fits(t, "select", strings.Split(m.screen(), "\n"), width)
		escapes(t, "select", m.screen(), p)
		keysTo(m, `"nn"`)
		fits(t, "select filtered", strings.Split(m.screen(), "\n"), width)
		keysTo(m, "end", "enter", "enter")
		fits(t, "select another", strings.Split(m.screen(), "\n"), width)
		escapes(t, "select another", m.screen(), p)
		m = newSelect(strings.Repeat("Which one? ", 12), items, nil, p)
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		keysTo(m, "enter")
		fits(t, "select record", []string{m.screen()}, width)
	})
	short := newSelect("Which extension?", many, nil, plain)
	short.Update(tea.WindowSizeMsg{Width: 200, Height: 6})
	if lines := strings.Split(short.screen(), "\n"); len(lines) != 6 || len(lines[1]) > maxWidth {
		t.Errorf("a short terminal:\n%s", short.screen())
	}
}

// A box's words are made safe before they are drawn: no escape of theirs reaches the terminal.
func TestSelectDrawsSafeWords(t *testing.T) {
	m := newSelect("Which \x1b[31mone?", []Item{{Name: "evil\x1b]0;title\x07", Note: "\x1b[2J"}}, nil, plain)
	if s := m.screen(); strings.Contains(s, "\x1b") {
		t.Errorf("an escape is drawn: %q", s)
	}
}

// The runner on a terminal: the typed keys choose; Ctrl-C and Esc cancel; without a terminal nothing is read or drawn.
func TestSelectRuns(t *testing.T) {
	var out bytes.Buffer
	i, err := Select(bounded(t), onTerm("\x1b[B\r", &out), "Which extension?", extensions())
	if err != nil || i != 1 || out.Len() == 0 {
		t.Fatalf("chose %d: %v (%d bytes drawn)", i, err, out.Len())
	}
	for _, typed := range []string{"\x03", "\x1b[B\x1b"} {
		i, err := Select(bounded(t), onTerm(typed, &bytes.Buffer{}), "Which extension?", extensions())
		if !errors.Is(err, ErrCancelled) || i != -1 || err.Error() != "cancelled" {
			t.Errorf("%q: %d %v", typed, i, err)
		}
	}
	// not a terminal; a terminal with no input, or no output, asks nothing either
	for _, c := range []struct{ terminal, in, out bool }{{false, true, true}, {true, false, true}, {true, true, false}} {
		in := &untouched{}
		var drawn bytes.Buffer
		term := Term{Terminal: c.terminal}
		if c.in {
			term.In = in
		}
		if c.out {
			term.Out = &drawn
		}
		i, err := Select(bounded(t), term, "Which extension?", extensions())
		if !errors.Is(err, ErrNoTerminal) || i != -1 || in.read || drawn.Len() != 0 {
			t.Errorf("%+v: %d %v, read %v, drew %q", c, i, err, in.read, drawn.String())
		}
	}
	if _, err := Select(bounded(t), Term{}, "Which extension?", nil); err == nil || errors.Is(err, ErrNoTerminal) {
		t.Errorf("nothing to choose from: %v", err)
	}
	// typed: a filter, then Enter on what it keeps; the another row's text; an empty list with its another row
	if i, err := Select(bounded(t), onTerm("DOCK\r", &bytes.Buffer{}), "Which extension?", extensions()); err != nil || i != 2 {
		t.Errorf("filtered: %d %v", i, err)
	}
	a := Another{Label: "id"}
	for _, c := range []struct {
		items []Item
		typed string
		i     int
		text  string
	}{
		{extensions(), "mise\r", 1, ""},
		{extensions(), "new-one\r\r", -1, "new-one"},
		{nil, "\r  spaced \r", -1, "spaced"},
	} {
		i, text, err := SelectAnother(bounded(t), onTerm(c.typed, &bytes.Buffer{}), "Which extension?", c.items, a)
		if err != nil || i != c.i || text != c.text {
			t.Errorf("%q: %d %q %v", c.typed, i, text, err)
		}
	}
	if _, _, err := SelectAnother(bounded(t), onTerm("\r\r\x1b", &bytes.Buffer{}), "Which extension?", nil, a); !errors.Is(err, ErrCancelled) {
		t.Errorf("an empty text is refused, then esc cancels: %v", err)
	}
}

// A note that comes later: the list shows at once with the item's Note, a slow note holds nothing back, the row takes
// the note when it comes and the selection stays; another of an item's names finds it.
func TestSelectNotesComeLater(t *testing.T) {
	release := make(chan struct{})
	items := []Item{{Name: "shop", Note: "reading", Also: []string{"acme/web"}, Later: func(context.Context) string { <-release; return "main · no changes" }},
		{Name: "acme/api", Note: "not opened yet"}}
	m := newSelect("Which project or repository?", items, nil, plain)
	if keysTo(m, "down") || !strings.Contains(m.screen(), "reading") || strings.Contains(m.screen(), "main") {
		t.Fatalf("before the note:\n%s", m.screen())
	}
	reads := m.Init()
	if reads == nil {
		t.Fatal("no read")
	}
	read := make(chan tea.Msg, 1)
	go func() { // one read: the batch is the read itself
		msg := reads()
		if batch, ok := msg.(tea.BatchMsg); ok && len(batch) == 1 {
			msg = batch[0]()
		}
		read <- msg
	}()
	select {
	case <-read:
		t.Fatal("the note came before its read ended")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	m.Update(<-read)
	if !strings.Contains(m.screen(), "main · no changes") || m.list.Selected() != 1 || items[0].Note != "reading" {
		t.Errorf("after the note (selected %d, the caller's note %q):\n%s", m.list.Selected(), items[0].Note, m.screen())
	}
	if keysTo(m, `"WEB"`) || len(m.shown) != 1 || m.shown[0] != 0 {
		t.Errorf("a member's name keeps %v", m.shown)
	}
}

// A note still read when the choice is made stops with it: its context ends as Select returns.
func TestSelectEndsTheNotesAtTheChoice(t *testing.T) {
	started, ended := make(chan struct{}), make(chan struct{})
	items := []Item{{Name: "shop", Note: "reading", Later: func(ctx context.Context) string {
		close(started)
		<-ctx.Done()
		close(ended)
		return ""
	}}, {Name: "acme/api"}}
	in, keys := io.Pipe()
	go func() {
		<-started
		_, _ = keys.Write([]byte("\r"))
	}()
	t.Cleanup(func() { _ = keys.Close() })
	if i, err := Select(bounded(t), Term{In: in, Out: &bytes.Buffer{}, Terminal: true}, "Which?", items); err != nil || i != 0 {
		t.Fatalf("chose %d: %v", i, err)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the note still runs after the choice")
	}
}

// hangBound: the test ends at this bound only when a bug leaves its fake terminal waiting. Under the battery's load 20
// s cancelled tests that pass, so the bound is a minute and a half.
const hangBound = 90 * time.Second
