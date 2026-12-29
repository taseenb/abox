package diag

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

func twoStates() *HarnessStatus {
	roles := func(ref, key string) []StatusRole {
		return []StatusRole{{Role: "default", Ref: ref, Key: key}, {Role: "small", UsesDefault: true}}
	}
	return &HarnessStatus{Default: "opencode", Harnesses: []HarnessState{
		{ID: "opencode", Name: "OpenCode", Default: true, Version: "1.0.0",
			Pins:       []HarnessPin{{Name: "opencode-ai", Version: "2.4.1", Installed: "2.4.1", Pinned: true}},
			Models:     roles("deepseek/deepseek-flash", "sealed"),
			Credential: &StatusAuth{Mode: "keys", Providers: []string{"deepseek"}}, MissingKeys: []string{},
			Service: HarnessUnit{Unit: "abox-opencode.service", State: "idle"}, Server: HarnessUnit{Unit: "abox-dev-opencode.service", State: "inactive"},
			Sessions: 1, Runs: HarnessRuns{Running: 2, EndedToday: 3, SpendToday: 1.5},
			Plugins: []string{}, MCPServers: []string{"memory"}, Unwired: []string{}},
		{ID: "claude-code", Name: "Claude", Version: "1.0.0",
			Pins:       []HarnessPin{{Name: "sdk", Version: "1.3.1", Installed: "1.3.0"}, {Name: "cli", Version: "2.0.0"}},
			Models:     roles("anthropic/claude-sonnet-5-5", "missing"),
			Credential: &StatusAuth{Mode: "none", Providers: []string{"anthropic"}}, MissingKeys: []string{"anthropic"},
			Service: HarnessUnit{Unit: "abox-claude-code.service", State: "failed"}, Server: HarnessUnit{Unit: "abox-dev-claude-code.service", State: "active"},
			Plugins: []string{"hindsight"}, MCPServers: []string{"memory"}, Unwired: []string{"Notes"}},
	}}
}

// The compact view: a block each, the default marked by what it does; the cheap problems after the blocks, each with its
// fix, and Next names the full view of the first harness with one. Through a client, the hints are its.
func TestTheHarnessStatusViewIsCompact(t *testing.T) {
	got := RenderHarnessStatus(twoStates(), &render.Renderer{Box: "prod"}, ui.Paint{Plain: true})
	want := `OpenCode (opencode) · for runs that name none
  Version     1.0.0
  Service     idle (starts on use)
  Credential  key: deepseek
  Model       deepseek/deepseek-flash
  Activity    1 session open · 2 runs now, 3 ended today · $1.50 today

Claude (claude-code)
  Version     1.0.0
  Service     failed
  Credential  no key
  Model       anthropic/claude-sonnet-5-5
  Activity    no session open · no run now · $0.00 today

✗ Claude: abox-claude-code.service failed. Run abox -b prod doctor to see why
! Claude: no key for anthropic. Run abox -b prod provider login anthropic
Next: abox -b prod harness status claude-code
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// a missing key's line has its fix: the full view says no more of it; an active unit's memory beside its state
	key := twoStates()
	key.Harnesses[1].Service = HarnessUnit{Unit: "abox-claude-code.service", State: "active", MemoryBytes: 312 << 20}
	if got := RenderHarnessStatus(key, nil, ui.Paint{Plain: true}); !strings.Contains(got, "\n  Service     active, 312MiB\n") {
		t.Errorf("an active unit's memory: %s", got)
	}
	if got := RenderHarnessStatus(key, nil, ui.Paint{Plain: true}); !strings.HasSuffix(got,
		"\n\n! Claude: no key for anthropic. Run sudo abox provider login anthropic\nMore detail: sudo abox harness status -v\n") {
		t.Errorf("a missing key: %s", got)
	}
	all := twoStates()
	all.Harnesses[1] = all.Harnesses[0]
	all.Harnesses[1].Default = false
	if got := RenderHarnessStatus(all, nil, ui.Paint{Plain: true}); got[len(got)-len("More detail: sudo abox harness status -v\n"):] !=
		"More detail: sudo abox harness status -v\n" {
		t.Errorf("no problem: %s", got)
	}
	if got := RenderHarnessStatus(&HarnessStatus{}, nil, ui.Paint{Plain: true}); got != "This box has no harness. Run sudo abox ext add claude-code or sudo abox ext add opencode to add one\n" {
		t.Errorf("none: %q", got)
	}
}

// The full view (an ID, -v): the pins, the person's server, every role, the wiring, and the doctor's rows about the
// harness instead of the cheap problems (a missing key the doctor says once); no Next: each row names its fix.
func TestTheHarnessStatusViewInFull(t *testing.T) {
	st := twoStates()
	st.Checked = true
	st.Harnesses = st.Harnesses[1:]
	st.Harnesses[0].Checks = []Check{
		{StatusFail, "extension claude-code", "abox-claude-code.service is failed", "claude-code"},
		{StatusWarn, "provider anthropic", "no key sealed. Run sudo abox provider login anthropic", "claude-code"},
	}
	got := RenderHarnessStatus(st, nil, ui.Paint{Plain: true})
	want := `Claude (claude-code)
  Version     1.0.0
  Service     failed
  Server      active · your sessions' server
  Credential  no key
  Models      default  anthropic/claude-sonnet-5-5
              small    = default
  Pins        sdk 1.3.1 · installed 1.3.0
              cli 2.0.0 · not installed
  Activity    no session open · no run now · $0.00 today
  Plugins     hindsight
  MCP         memory
  Not wired   Notes · they give Claude nothing

✗ extension claude-code: abox-claude-code.service is failed
! provider anthropic: no key sealed. Run sudo abox provider login anthropic
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// A sign-in's end, from the harness's file: the date it ends; one that ended or none is a problem with
// its fix, said once (in full, by the doctor's provider row when there is one); no file read keeps the words.
func TestTheHarnessStatusViewSaysTheSigninsEnd(t *testing.T) {
	signin := func(s *SigninEnd, checks ...Check) *HarnessStatus {
		st := twoStates()
		h := &st.Harnesses[1]
		h.Models[0].Key = "sign-in"
		h.Credential, h.MissingKeys, h.Signin, h.Checks = &StatusAuth{Mode: "sign-in", Providers: []string{"anthropic"}}, []string{}, s, checks
		h.Service.State = "active"
		return st
	}
	for _, c := range []struct {
		s           *SigninEnd
		words, said string
	}{
		{nil, "signed in (subscription)", ""},
		{&SigninEnd{State: "until", EndsAt: "2027-01-01T08:00:00Z"}, "signed in (subscription) until 2027-01-01", ""},
		{&SigninEnd{State: "ended", EndsAt: "2026-12-01T08:00:00Z"}, "sign-in ended on 2026-12-01",
			"! Claude: its sign-in ended on 2026-12-01. Run sudo abox harness login claude-code\n"},
		{&SigninEnd{State: "none"}, "not signed in", "! Claude: it is not signed in. Run sudo abox harness login claude-code\n"},
	} {
		got := RenderHarnessStatus(signin(c.s), nil, ui.Paint{Plain: true})
		if !strings.Contains(got, "  Credential  "+c.words+"\n") || c.said != "" && !strings.Contains(got, c.said) ||
			c.said == "" && strings.Contains(got, "! Claude") {
			t.Errorf("%+v: %s", c.s, got)
		}
	}
	// in full, the doctor's provider row says it: once
	st := signin(&SigninEnd{State: "none"}, Check{StatusWarn, "provider anthropic", "no key, and the harness is not signed in. Run sudo abox harness login claude-code", "claude-code"})
	st.Checked = true
	if got := RenderHarnessStatus(st, nil, ui.Paint{Plain: true}); strings.Count(got, "not signed in") != 2 ||
		strings.Contains(got, "it is not signed in") {
		t.Errorf("in full: %s", got)
	}
}
