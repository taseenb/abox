package repoflow

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// Ctrl-D at a question ends the questions and says so; a piped value is no answer; Ctrl-C exits 130.
func TestCtrlDAtAQuestionEndsTheQuestions(t *testing.T) {
	ask := &systest.FakePrompter{Fail: sys.ErrNoInput}
	_, err := Ask(ask, &bytes.Buffer{}, Suggest(sys.DotenvEntry{Name: "APP_MODE"}))
	if err == nil || err.Error() != "no answer was given, so nothing was changed. Ctrl-D ends the questions" {
		t.Fatalf("%v", err)
	}
	var exit *flow.ExitError
	if err := PromptError(sys.ErrInterrupted); !errors.As(err, &exit) || exit.Code != 130 {
		t.Errorf("Ctrl-C: %v", err)
	}
}

// A repeated name can only be skipped, every line of it, with one reason naming it once.
func TestRepeatedNamesTheNamesGivenMoreThanOnce(t *testing.T) {
	entry := func(name string, line int, problem string) sys.DotenvEntry {
		return sys.DotenvEntry{Name: name, Line: line, Problem: problem}
	}
	got := Repeated([]sys.DotenvEntry{
		entry("A", 1, ""), entry("B", 2, ""), entry("A", 3, ""),
		entry("C", 4, ""), entry("C", 5, ""), entry("C", 6, ""),
		entry("D", 7, ""), entry("D", 8, ""), entry("D", 9, ""), entry("D", 10, ""), entry("D", 11, ""),
		entry("E", 12, ""), entry("E", 13, "its value spans several lines (a repository value is one line)"),
		entry("", 14, "not NAME=value"), entry("", 15, "not NAME=value"),
		entry("a", 16, ""),
	})
	want := map[string]string{
		"A": "A is given twice (lines 1 and 3): one may be imported",
		"C": "C is given 3 times (lines 4, 5 and 6): one may be imported",
		"D": "D is given 5 times (lines 7, 8, 9 and 2 more): one may be imported",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
}
