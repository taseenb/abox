package ui

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// streamTexts: answers as a model writes them: paragraphs, headings, nested lists with their paragraphs, fenced code
// (one never closed), quotes, a table whose delimiter row comes after its first line, a rule, inline marks.
var streamTexts = []string{
	"Run **abox repos add OWNER/NAME**, then `abox apply`.\n\nThat is all.",
	"# Adding a repository\n\nRun this:\n\n```sh\nabox repos add acme/web\n\nabox apply\n```\n\nThen check:\n\n- `abox status`\n- the doctor\n  - its rows\n\n  a paragraph of the item\n- last\n\n1. one\n2. two\n",
	"> a quote\n> on two lines\n\nname | value\n---|---\na | b\n\n---\n\n*em* and _em_ and [a link](https://example.test)\nwrapped onto the paragraph",
	"text before a fence\n```\nnever closed\n# not a heading\n",
	"  \n\n\nleading blank lines\n\n\n\ntrailing ones\n\n\n",
	"a|b\n---|---\nc|d\nafter the table",
	"one paragraph with no line break at all, long enough to wrap at a narrow width more than once or twice",
	"\x1b[31mred\x1b[0m and a bell\a\n\n- item with ‮ a bidi control",
}

func streamed(t *testing.T, text string, pieces []string, width int, color bool) string {
	t.Helper()
	var out strings.Builder
	m := NewMarkdownStream(&out, width, color)
	for _, p := range pieces {
		if err := m.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.End(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// However the text is cut, the stream draws what Markdown draws of the whole.
func TestAMarkdownStreamDrawsWhatMarkdownDraws(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i, text := range streamTexts {
		for _, width := range []int{24, 100} {
			for _, color := range []bool{false, true} {
				var whole strings.Builder
				if err := Markdown(&whole, text, width, color); err != nil {
					t.Fatal(err)
				}
				// at every byte, and in random pieces
				for at := 0; at <= len(text); at++ {
					if got := streamed(t, text, []string{text[:at], text[at:]}, width, color); got != whole.String() {
						t.Fatalf("text %d cut at %d (width %d, color %v):\n%q\nwant\n%q", i, at, width, color, got, whole.String())
					}
				}
				for n := 0; n < 50; n++ {
					var pieces []string
					for rest := text; rest != ""; {
						k := min(1+r.IntN(12), len(rest))
						pieces, rest = append(pieces, rest[:k]), rest[k:]
					}
					if got := streamed(t, text, pieces, width, color); got != whole.String() {
						t.Fatalf("text %d in pieces %q (width %d, color %v):\n%q\nwant\n%q", i, pieces, width, color, got, whole.String())
					}
				}
			}
		}
	}
}

// A block is drawn once the next has begun, never before: a paragraph waits for its end, then comes whole.
func TestAMarkdownStreamDrawsABlockWhenTheNextBegins(t *testing.T) {
	var out strings.Builder
	m := NewMarkdownStream(&out, 80, false)
	step := func(piece, want string) {
		t.Helper()
		if err := m.Add(piece); err != nil {
			t.Fatal(err)
		}
		if out.String() != want {
			t.Errorf("after %q: %q, want %q", piece, out.String(), want)
		}
	}
	step("Run this ", "")
	step("now.\n", "")
	step("\n", "")
	step("# Next", "")
	step("\n", "Run this now.\n")
	step("- a\n- b\n", "Run this now.\n\nNext\n\n- a\n")
	if err := m.End(); err != nil || out.String() != "Run this now.\n\nNext\n\n- a\n- b\n" {
		t.Errorf("%q %v", out.String(), err)
	}
	var empty strings.Builder
	e := NewMarkdownStream(&empty, 80, false)
	if err := e.End(); err != nil || empty.Len() != 0 {
		t.Errorf("an empty text: %q", empty.String())
	}
}
