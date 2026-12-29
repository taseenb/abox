package render

import "testing"

// Every control a box could plant is drawn as "?".
func TestCleanDrawsNoControl(t *testing.T) {
	cases := []struct{ in, want string }{
		{"plain text, café ✓", "plain text, café ✓"},
		{"\x1b[2J\x1b]0;title\x07fix", "?[2J?]0;title?fix"},
		{"a\rb\x00c\x7fd", "a?b?c?d"},
		{"c1 \u009b31m", "c1 ?31m"},
		{"bidi ‮evil‬ ⁦x⁩ ‏؜", "bidi ?evil? ?x? ??"},
		{"sep line ", "sep?line?"},
		{"bad \xff\xfe utf8", "bad � utf8"},
		{"tab\tand\nnewline", "tab\tand\nnewline"},
	}
	for _, c := range cases {
		if got := Clean(c.in); got != c.want {
			t.Errorf("Clean(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := Line("a\tb\nc\x1b"); got != "a b c?" {
		t.Errorf("Line: %q", got)
	}
}
