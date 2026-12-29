package main

import (
	"flag"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/cli"
)

// Every visible command's help has one shape: a summary that fits `abox help all` on one line, a Long of at most
// helpLongMax lines (what the command does and when, its options listed apart), examples when it takes a word or an
// option, and Args that name its words only (help lists the options).

const (
	// helpSummaryMax: help all's right column at its widest left one (cli's leftMax, 32: 100 - 2 - 32 - 2).
	helpSummaryMax = 64
	helpLongMax    = 6
)

// pendingLifeCycle: the commands being rewritten now whose help does not have its shape yet. It ends empty.
var pendingLifeCycle = map[string]bool{}

// visibleOptions: the options help lists for c, beside --json (every command's answer) and -v, -h (help's own).
func visibleOptions(c *cli.Command) []string {
	var names []string
	for _, info := range testRegistry().Describe(true) {
		if info.Command != c.Name() {
			continue
		}
		for _, f := range info.Flags {
			if f.Name != "json" && !strings.HasPrefix(f.Usage, cli.HiddenFlag) {
				names = append(names, f.Name)
			}
		}
	}
	return names
}

// helpShape: what c's help lacks.
func helpShape(c *cli.Command) []string {
	var lacks []string
	if n := utf8.RuneCountInString(c.Summary); n == 0 || n > helpSummaryMax || strings.Contains(c.Summary, "\n") {
		lacks = append(lacks, "a one-line summary of at most 64 columns")
	}
	if long := c.LongText(); long != "" && len(strings.Split(long, "\n")) > helpLongMax {
		lacks = append(lacks, "a Long of at most 6 lines")
	}
	if len(c.Examples) == 0 && (strings.TrimSpace(c.Args) != "" || len(visibleOptions(c)) > 0) {
		lacks = append(lacks, "examples (it takes a word or an option)")
	}
	for _, word := range strings.Fields(strings.NewReplacer("[", " ", "]", " ", "|", " ").Replace(c.Args)) {
		if strings.HasPrefix(word, "-") || word == "options" {
			lacks = append(lacks, "Args without options ("+word+")")
		}
	}
	return lacks
}

func TestEveryHelpHasItsShape(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range testRegistry().All() {
		if c.Hidden {
			continue
		}
		seen[c.Name()] = true
		lacks := helpShape(c)
		switch {
		case len(lacks) > 0 && !pendingLifeCycle[c.Name()]:
			t.Errorf("abox %s's help lacks %s", c.Name(), strings.Join(lacks, "; "))
		case len(lacks) == 0 && pendingLifeCycle[c.Name()]:
			t.Errorf("abox %s's help has its shape: take it out of pendingLifeCycle", c.Name())
		}
	}
	for name := range pendingLifeCycle {
		if !seen[name] {
			t.Errorf("pendingLifeCycle names %s, which is no visible command", name)
		}
	}
}

// The shape test tells a help that has its shape from one that lacks each part.
func TestTheHelpShapeTestFindsWhatAHelpLacks(t *testing.T) {
	ok := cli.Simple(cli.Spec{Path: []string{"x"}, Args: "[NAME]", Summary: "do x", Examples: []string{"abox x"},
		Where: cli.OnClient}, nil)
	if lacks := helpShape(ok); len(lacks) != 0 {
		t.Fatalf("a good help lacks %v", lacks)
	}
	bad := cli.Define(cli.Spec{Path: []string{"x"}, Args: "[--fix] [options] NAME", Summary: strings.Repeat("y", 65),
		Long: strings.Repeat("a line.\n", 7), Where: cli.OnClient}, func(fs *flag.FlagSet, r *struct{}) {}, nil)
	want := []string{"a one-line summary of at most 64 columns", "a Long of at most 6 lines", "examples (it takes a word or an option)",
		"Args without options (--fix)", "Args without options (options)"}
	if got := helpShape(bad); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("%q", got)
	}
}
