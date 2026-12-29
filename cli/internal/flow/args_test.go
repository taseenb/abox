package flow

import (
	"errors"
	"flag"
	"slices"
	"strings"
	"testing"
)

func argsSet() (*flag.FlagSet, *string, *bool) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	return fs, fs.String("source", "", ""), fs.Bool("yes", false, "")
}

func TestParseArgsMixesOptionsAndPositions(t *testing.T) {
	fs, source, yes := argsSet()
	got, verbose, err := ParseArgs(fs, []string{"a", "-v", "--source", "-", "-", "--yes", "b", "--", "--source", "-v"})
	if err != nil || !verbose || *source != "-" || !*yes || !slices.Equal(got, []string{"a", "-", "b", "--source", "-v"}) {
		t.Errorf("%q verbose %v source %q yes %v: %v", got, verbose, *source, *yes, err)
	}
	for args, want := range map[string]string{
		"--nope":      "unknown option: --nope",
		"--v=1":       "unknown option: --v=1",
		"a --source":  "option --source needs a value",
		"--yes=maybe": `bad value "maybe" for --yes`,
	} {
		fs, _, _ := argsSet()
		if _, _, err := ParseArgs(fs, strings.Fields(args)); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: %v, want %s", args, err, want)
		}
	}
	if _, _, err := ParseArgs(fs, []string{"--help"}); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("--help: %v", err)
	}
}

// A value is its option's, whatever it looks like: --verbose after --source is no global option.
func TestWordsKeepAValueWithItsOption(t *testing.T) {
	fs, _, _ := argsSet()
	words := Words(fs, []string{"--source", "--verbose", "--yes", "x", "--source"})
	var got []string
	for _, w := range words {
		got = append(got, strings.Join(w.Args, "+"))
	}
	if !slices.Equal(got, []string{"--source+--verbose", "--yes", "x", "--source"}) || words[0].Verbose() || words[3].HasValue {
		t.Errorf("%q", got)
	}
}
