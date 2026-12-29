package ui

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// mdGolden compares got with testdata/markdown/NAME (the golden helper's root, one folder over).
func mdGolden(t *testing.T, name, got string) {
	t.Helper()
	golden(t, filepath.Join("..", "markdown", name), got)
}

func markdown(t *testing.T, text string, width int, color bool) string {
	t.Helper()
	var b bytes.Buffer
	if err := Markdown(&b, text, width, color); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// The sample has every element: plain and in colour, at 60 and 100 columns.
func TestMarkdownRendersTheSample(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "markdown", "sample.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{60, 100} {
		for _, color := range []bool{false, true} {
			name := fmt.Sprintf("sample.w%d.txt", width)
			if color {
				name = fmt.Sprintf("sample.w%d.color.txt", width)
			}
			got := markdown(t, string(data), width, color)
			mdGolden(t, name, got)
			if !color && strings.Contains(got, "\x1b") {
				t.Errorf("%s: an escape without colour", name)
			}
			if color && ansi.Strip(got) != strings.ReplaceAll(markdown(t, string(data), width, false), "- ", "• ") {
				// colour adds styles and the bullet, nothing else
				t.Errorf("%s: colour changed the text", name)
			}
		}
	}
}

// A line is never wider than the width, but a code block's, a table's, or one holding a single word too long for it.
func TestMarkdownWrapsToTheWidth(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "markdown", "sample.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{40, 60, 100} {
		for _, l := range strings.Split(markdown(t, string(data), width, false), "\n") {
			if ansi.StringWidth(l) <= width || strings.HasPrefix(l, "  ") && !strings.Contains(strings.TrimSpace(l), " ") {
				continue
			}
			if strings.HasPrefix(l, "|") || strings.Contains(l, "sudo abox repos add") || strings.Contains(l, "tab-indented") {
				continue
			}
			t.Errorf("width %d: %q is %d wide", width, l, ansi.StringWidth(l))
		}
	}
	long := strings.Split(strings.TrimSuffix(markdown(t, strings.Repeat("word ", 40), 0, false), "\n"), "\n")
	for _, l := range long[:len(long)-1] {
		if ansi.StringWidth(l) > 80 || ansi.StringWidth(l) < 75 {
			t.Errorf("width 0 is 80: %q", l)
		}
	}
}

// No escape sequence or control character of the text reaches the terminal; colour is only the renderer's own.
func TestMarkdownDropsTheTextsEscapes(t *testing.T) {
	text := "# Title \x1b[31mred\x1b[0m\n\nclear \x1b[2J screen, a \x1b]8;;https://x.test\x07link\x1b]8;;\x07, a bell\a, a \u009b31m C1 \x1b\n\n" +
		"```\ncode \x1b[1mbold\x1b[0m\r\n```\n"
	plain := markdown(t, text, 80, false)
	if strings.ContainsAny(plain, "\x1b\a\r\u009b") {
		t.Errorf("plain: %q", plain)
	}
	if want := "Title red\n\nclear screen, a link, a bell, a 31m C1\n\n  code bold\n"; plain != want {
		t.Errorf("plain:\n%q\nwant\n%q", plain, want)
	}
	color := markdown(t, text, 80, true)
	if strings.ContainsAny(color, "\a\r\u009b") || strings.Contains(color, "\x1b[31m") || strings.Contains(color, "\x1b]") ||
		strings.Contains(color, "\x1b[2J") || ansi.Strip(color) != plain {
		t.Errorf("colour: %q", color)
	}
}

// The spans' markers go whichever the colour; a marker that opens or closes nothing stays text.
func TestMarkdownInlineSpans(t *testing.T) {
	for in, want := range map[string]string{
		"**bold** and *em* and _em_":            "bold and em and em",
		"***both*** at once":                    "both at once",
		"`a *b* c` stays":                       "a *b* c stays",
		"`` a `tick` ``":                        "a `tick`",
		"snake_case_name and __init__":          "snake_case_name and __init__",
		"2 * 3 * 4 and a lone **":               "2 * 3 * 4 and a lone **",
		`\*not em\* and \_`:                     "*not em* and _",
		"[the guide](https://g.test \"title\")": "the guide (https://g.test)",
		"[https://g.test](https://g.test)":      "https://g.test",
		"![alt](p.png) and [empty]()":           "alt (p.png) and empty",
		"[not a link] (here)":                   "[not a link] (here)",
		"**bold `code` bold**":                  "bold code bold",
	} {
		if got := strings.TrimSuffix(markdown(t, in, 80, false), "\n"); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := markdown(t, "a **b** *c* `d` **`e`**", 80, true); got != "a \x1b[1mb\x1b[0m \x1b[3mc\x1b[0m \x1b[2md\x1b[0m \x1b[1;2me\x1b[0m\n" {
		t.Errorf("colour: %q", got)
	}
	if got := markdown(t, "## A **bold** heading", 80, true); got != "\x1b[1mA\x1b[0m \x1b[1mbold\x1b[0m \x1b[1mheading\x1b[0m\n" {
		t.Errorf("a heading: %q", got)
	}
}

// Blocks: one blank line between two (none between a list's items), none at either end; lists nest by indentation.
func TestMarkdownBlocks(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"\n\n# One\n\n\n\nText\n\n\n", "One\n\nText\n"},
		{"Text\n# Head\nMore", "Text\n\nHead\n\nMore\n"},
		{"- a\n- b\n  - c\n    - d\n- e", "- a\n- b\n  - c\n    - d\n- e\n"},
		{"1. one\n2. two\n10. ten", "1. one\n2. two\n10. ten\n"},
		{"- a\nlazy line\n\n  second paragraph\n- b", "- a lazy line\n\n  second paragraph\n\n- b\n"},
		{"- a\n\nafter", "- a\n\nafter\n"},
		{"> one\n> > two", "│ one\n│\n│ │ two\n"},
		{"a | b\n---|---\n1 | 2\n\nafter", "a | b\n---|---\n1 | 2\n\nafter\n"},
		{"```\nopen to the end\n", "  open to the end\n"},
		{"#notaheading\n\n####### seven", "#notaheading\n\n####### seven\n"},
		{"Text\n#\nMore", "Text\n\nMore\n"},
		{"", ""},
	} {
		if got := markdown(t, c.in, 80, false); got != c.want {
			t.Errorf("%q:\n%q\nwant\n%q", c.in, got, c.want)
		}
	}
}

// Bidirectional controls and U+2028/9 (which reorder or break what follows: a command drawn in another order than its
// bytes) are drawn as "?", as render.Clean draws them, code blocks included.
func TestMarkdownMarksBidiControls(t *testing.T) {
	text := "run a ‮gnp.exe‬ b\n\n```\nrm ⁦x⁩ ‏y\n```\n"
	got := markdown(t, text, 80, false)
	if want := "run a ?gnp.exe? b\n\n  rm ?x? ?y\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A quote nests 8 deep at most, deeper lines drawn as text: 16,000 `>` draw at once, never quadratically.
func TestMarkdownBoundsTheQuoteDepth(t *testing.T) {
	start := time.Now()
	got := markdown(t, strings.Repeat(">", 16000)+" deep", 80, false)
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Errorf("took %v", took)
	}
	if n := strings.Count(got, "│"); n != quoteMax {
		t.Errorf("%d levels drawn, want %d: %.200q", n, quoteMax, got)
	}
	if !strings.Contains(got, "deep") {
		t.Errorf("the text is gone: %.200q", got)
	}
	if got := markdown(t, "> a\n> > b\n", 80, false); got != "│ a\n│\n│ │ b\n" && got != "│ a\n│ │ b\n" {
		t.Errorf("two levels: %q", got)
	}
}
