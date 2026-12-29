package picker

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
)

// screenAsk answers as a harness: providers with a key (or the sign-in) first, a page of 3; "fail" is not answered.
func screenAsk(_ context.Context, q box.CatalogQuery) (*box.ModelCatalog, error) {
	if q.Query == "fail" {
		return nil, errors.New("the harness did not start")
	}
	all := []box.CatalogModel{
		{Ref: "anthropic/claude-opus-5-5", Provider: "anthropic", Cost: &box.CatalogCost{Input: 4, Output: 20}, Context: 1000000,
			Variants: []string{"low", "medium", "high", "xhigh", "max"}, DefaultVariant: "high"},
		{Ref: "anthropic/claude-sonnet-5-5", Provider: "anthropic", Cost: &box.CatalogCost{Input: 3, Output: 15}, Context: 1000000,
			Variants: []string{"low", "medium", "high", "xhigh", "max"}},
		{Ref: "deepseek/deepseek-flash", Provider: "deepseek", Cost: &box.CatalogCost{Input: 0.15, Output: 0.6}, Context: 1000000,
			Variants: []string{"none", "low", "high", "max"}},
		{Ref: "openrouter/qwen/qwen3-coder-480b-a35b-instruct", Provider: "openrouter", Context: 262144},
	}
	c := &box.ModelCatalog{Providers: []box.CatalogProvider{{ID: "anthropic", SignIn: true}, {ID: "deepseek", KeySealed: true}, {ID: "openrouter"}}}
	for _, m := range all {
		if strings.Contains(m.Ref, q.Query) {
			c.Models = append(c.Models, m)
		}
	}
	if len(c.Models) > q.Limit {
		c.Models, c.Next = c.Models[:q.Limit], "more"
	}
	return c, nil
}

func screenRoles() []Role {
	return []Role{
		{Name: "default", Current: "anthropic/claude-sonnet-5-5#medium", Price: "3/15", Key: "sign-in"},
		{Name: "small", Current: "anthropic/claude-sonnet-5-5#low", Clear: true, Price: "3/15", Key: "sign-in"},
		{Name: "triage", Clear: true},
		{Name: "lead", Current: "anthropic/claude-opus-5-5#high", Clear: true, Price: "4/20", Key: "sign-in"},
		{Name: "builder", Current: "anthropic/claude-opus-5-5#high", Clear: true, Price: "4/20", Key: "sign-in"},
		{Name: "reviewer", Current: "deepseek/deepseek-flash", Clear: true, Price: "0.15/0.6", Key: "no key"},
	}
}

// staged: triage gets deepseek-flash#low (searched, its variant chosen), lead is cleared; the cursor on lead.
var staged = keys([]string{"down", "down", "enter"}, typed("deep"), []string{"enter", "down", "down", "enter", "down", "c"})

// Each state of the view, from two changes staged: its keys (the last one's command left out when out: a question on
// its way).
var screenStates = []struct {
	name string
	keys []string
	out  bool
}{
	{"roles", nil, false},
	{"searching", []string{"down", "enter"}, true},
	{"results", []string{"down", "enter"}, false},
	{"empty", []string{"down", "enter", "z"}, false},
	{"error", keys([]string{"down", "enter"}, typed("fail")), false},
	{"variant", []string{"down", "enter", "enter"}, false},
	{"summary", []string{"s"}, false},
	{"confirm-quit", []string{"q"}, false},
	{"help", []string{"?"}, false},
}

// screenOf: the view at width (24 rows) in state s.
func screenOf(width int, getenv func(string) string, keys []string, out bool) *Model {
	m := New(context.Background(), Options{Roles: screenRoles(), Ask: screenAsk, Box: "box-1", Harness: "Claude", Page: 3,
		Getenv: getenv})
	m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
	run(m, staged...)
	if out {
		run(m, keys[:len(keys)-1]...)
		m.Update(press(keys[len(keys)-1]))
		return m
	}
	return run(m, keys...)
}

// The screen of every state at 60 and 100 columns (testdata/golden/screens): plain, and in colour within the width.
func TestTheScreens(t *testing.T) {
	colour := func(k string) string { return map[string]string{"TERM": "xterm-256color"}[k] }
	for _, s := range screenStates {
		var got strings.Builder
		for _, width := range []int{60, 100} {
			screen := screenOf(width, nil, s.keys, s.out).Screen()
			got.WriteString("=== " + s.name + " at " + map[int]string{60: "60", 100: "100"}[width] + " columns\n" + screen + "\n")
			painted := screenOf(width, colour, s.keys, s.out).Screen()
			if !strings.Contains(painted, "\x1b[") || ansi.Strip(painted) != screen {
				t.Errorf("%s at %d: the colours change the text:\n%s", s.name, width, ansi.Strip(painted))
			}
			for _, l := range strings.Split(painted, "\n") {
				if w := ansi.StringWidth(l); w > width {
					t.Errorf("%s: a line of %d cells at %d: %q", s.name, w, width, ansi.Strip(l))
				}
			}
		}
		clitest.Golden(t, "screens/"+s.name+".txt", got.String())
	}
}

// NO_COLOR, or a dumb terminal, draws no colour.
func TestNoColour(t *testing.T) {
	for _, env := range []map[string]string{{"TERM": "xterm-256color", "NO_COLOR": "1"}, {"TERM": "dumb"}} {
		m := screenOf(100, func(k string) string { return env[k] }, []string{"down", "enter"}, false)
		if strings.Contains(m.Screen(), "\x1b") {
			t.Errorf("%v: escapes:\n%q", env, m.Screen())
		}
	}
}
