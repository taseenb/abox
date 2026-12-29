package cli

import (
	"strings"
	"testing"
)

// Help shows Args without its option groups: the options are listed apart.
func TestShownArgsDropTheOptionGroups(t *testing.T) {
	for args, want := range map[string]string{
		"":                                   "",
		"[options]":                          "",
		"[--fix] [--json] [--after-install]": "",
		"[--out DIR] [--skip ID]... [--scheduled]":           "",
		"[--dry-run] [ARCHIVE]":                              "[ARCHIVE]",
		"ID NAME [KEY=VALUE ...] [--secret KEY=PATH|-]":      "ID NAME [KEY=VALUE ...]",
		"ID | --from SOURCE":                                 "ID | --from SOURCE",
		"--dir DIR":                                          "--dir DIR",
		"default|small|--role ROLE PROVIDER/MODEL[#VARIANT]": "default|small|--role ROLE PROVIDER/MODEL[#VARIANT]",
	} {
		if got := shownArgs(args); got != want {
			t.Errorf("shownArgs(%q) = %q, want %q", args, got, want)
		}
	}
}

// A Long is wrapped again at the width: a paragraph's lines joined but after a sentence, an indented line kept, a
// table's row and its continuation wrapped under the row's text.
func TestLongLinesWrapAtTheWidth(t *testing.T) {
	long := "one two three\nfour five.\nsix\nseven\n\n  sudo abox x\n" +
		"  box   a b c d e f g h\n        i j\n  next  k\n"
	want := []string{
		"one two three four", "five.", "six seven", "",
		"  sudo abox x",
		"  box   a b c d e f", "        g h i j",
		"  next  k",
	}
	if got := longLines(long, 20); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The root page cuts a long summary after a whole word, after its clause when one ends late enough.
func TestCutWords(t *testing.T) {
	for _, c := range []struct {
		s     string
		width int
		want  string
	}{
		{"short", 10, "short"},
		{"one two three four", 12, "one two…"},
		{"one two, three four five", 20, "one two, three four…"},
		{"alpha beta gamma, delta epsilon", 24, "alpha beta gamma…"},
	} {
		if got := cutWords(c.s, c.width); got != c.want {
			t.Errorf("cutWords(%q, %d) = %q, want %q", c.s, c.width, got, c.want)
		}
	}
}

// A table's left column is as wide as its widest cell up to leftMax; a wider one takes a line of its own.
func TestATableWrapsItsTextUnderItself(t *testing.T) {
	var tbl helpTable
	tbl.row("a", strings.Repeat("word ", 30))
	tbl.row(strings.Repeat("x", leftMax+1), "text")
	var b strings.Builder
	tbl.write(&b, false)
	for _, line := range strings.Split(strings.TrimRight(b.String(), "\n"), "\n") {
		if len(line) > helpWidth {
			t.Errorf("a line of %d columns: %q", len(line), line)
		}
	}
	if !strings.Contains(b.String(), "\n  "+strings.Repeat("x", leftMax+1)+"\n     text\n") {
		t.Errorf("the wide cell:\n%s", b.String())
	}
}
