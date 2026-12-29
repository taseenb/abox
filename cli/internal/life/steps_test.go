package life

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// A clock that moves on by step seconds at each reading.
func ticking(step time.Duration) func() time.Time {
	t := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	return func() time.Time { t = t.Add(step); return t }
}

// The banner and the done line are the installer's bytes.
func TestTheStepsPrintTheInstallersBanners(t *testing.T) {
	var out bytes.Buffer
	ok := func() error { return nil }
	res := Steps{Out: &out, Now: ticking(2 * time.Second)}.Run([]Step{
		{Title: "service account", Do: ok},
		{Do: func() error { out.WriteString("   quiet\n"); return nil }},
		{Title: "linger so user services survive logout", Do: ok, NoDone: true},
		{Title: "web UI", Do: func() error { return errors.New("no") }},
		{Title: "never", Do: ok},
	})
	want := "\n== service account\n   done in 2s\n   quiet\n\n== linger so user services survive logout\n\n== web UI\n"
	if out.String() != want {
		t.Errorf("output:\n%q\nwant:\n%q", out.String(), want)
	}
	if res.Err == nil || res.Err.Error() != "no" || !res.Undone {
		t.Errorf("result %+v: the failed step's error, nothing to undo", res)
	}
}

// progressLog records a flow.Progress's steps as lines; starts too when it records them.
type progressLog struct {
	lines  []string
	starts bool
}

func (p *progressLog) Start(words string) func(bool, string) {
	if p.starts {
		p.lines = append(p.lines, "start "+words)
	}
	return func(ok bool, said string) { p.lines = append(p.lines, fmt.Sprintf("%v %s", ok, said)) }
}
func (p *progressLog) Say(words string)  { p.lines = append(p.lines, "say "+words) }
func (p *progressLog) Warn(words string) { p.lines = append(p.lines, "warn "+words) }

// A command that shows steps: each titled step is one (ok, or failed), its banner and done line are details; without
// details or steps the banners stay where they were.
func TestTheStepsOfAQuietCommand(t *testing.T) {
	var out, details bytes.Buffer
	p := &progressLog{}
	ok := func() error { return nil }
	res := Steps{Out: sys.Detailed(&out, &details), Now: ticking(2 * time.Second), Progress: p}.Run([]Step{
		{Title: "service account", Do: ok},
		{Title: "linger", Do: ok, NoDone: true},
		{Title: "web UI", Do: func() error { return errors.New("no") }},
	})
	if res.Err == nil || out.Len() != 0 {
		t.Errorf("result %+v, output %q", res, out.String())
	}
	if want := "\n== service account\n   done in 2s\n\n== linger\n\n== web UI\n"; details.String() != want {
		t.Errorf("details %q, want %q", details.String(), want)
	}
	if got := strings.Join(p.lines, "|"); got != "true service account|true linger|false web UI" {
		t.Errorf("steps %q", got)
	}
}

// A step's line: its Line (else its Title), its Said words as it ends ("!" for a warning); a Wait shows no line unless
// it fails; a Still one draws no spinner (it may ask) and says its line as it ends.
func TestTheStepsLines(t *testing.T) {
	var out, details bytes.Buffer
	p := &progressLog{starts: true}
	ok := func() error { return nil }
	res := Steps{Out: sys.Detailed(&out, &details), Now: ticking(time.Second), Progress: p}.Run([]Step{
		{Title: "service account", Line: "Accounts", Do: ok, Said: func() (string, bool) { return "Accounts · abox", false }},
		{Title: "directory manifest", Line: "Directories", Wait: true, Do: ok},
		{Title: "models", Line: "Models", Still: true, Do: ok},
		{Title: "credential validation", Line: "Credential check", Do: ok, Said: func() (string, bool) { return "github refused", true }},
		{Title: "admin configuration", Line: "Admin configuration", Still: true, Do: func() error { return errors.New("no") }},
	})
	if res.Err == nil || out.Len() != 0 {
		t.Fatalf("result %+v, output %q", res, out.String())
	}
	want := "start Accounts|true Accounts · abox|start Directories|true |say Models|start Credential check|true |warn github refused|" +
		"start Admin configuration|false Admin configuration"
	if got := strings.Join(p.lines, "|"); got != want {
		t.Errorf("steps\n%q\nwant\n%q", got, want)
	}
	if !strings.Contains(details.String(), "\n== directory manifest\n") || strings.Contains(details.String(), "Directories") {
		t.Errorf("the banners are the titles: %q", details.String())
	}
}

func TestTheStepsUndoNewestFirst(t *testing.T) {
	var log []string
	step := func(name string, fail bool, undo bool) Step {
		s := Step{Do: func() error {
			log = append(log, "do "+name)
			if fail {
				return errors.New(name + " failed")
			}
			return nil
		}}
		if undo {
			s.Undo = func() bool { log = append(log, "undo "+name); return name != "b" }
		}
		return s
	}
	var out bytes.Buffer
	steps := Steps{Out: &out, Now: ticking(time.Second)}
	res := steps.Run([]Step{step("a", false, true), step("b", false, true), step("c", true, false), step("d", false, true)})
	if got := strings.Join(log, ", "); got != "do a, do b, do c, undo b, undo a" {
		t.Errorf("order: %s", got)
	}
	if res.Err == nil || res.Err.Error() != "c failed" || res.Undone {
		t.Errorf("result %+v: the failed step, and an undo that did not verify", res)
	}
	log = nil
	if res := steps.Run([]Step{step("a", false, true)}); res.Err != nil || !res.Undone || strings.Join(log, ",") != "do a" {
		t.Errorf("a clean run: %+v %v", res, log)
	}
	if out.Len() != 0 {
		t.Errorf("title-less steps printed %q", out.String())
	}
}

// A step whose Do panics fails as an error, and the rollback runs.
func TestAPanickingStepRollsBack(t *testing.T) {
	var out bytes.Buffer
	undone := 0
	res := Steps{Out: &out, Now: time.Now}.Run([]Step{
		{Do: func() error { return nil }, Undo: func() bool { undone++; return true }},
		{Title: "boom", Do: func() error { panic("the units stopped") }},
	})
	if res.Err == nil || !strings.Contains(res.Err.Error(), "the units stopped") || !res.Undone || undone != 1 {
		t.Fatalf("got %v undone %v (%d)", res.Err, res.Undone, undone)
	}
	if !strings.Contains(out.String(), "goroutine") {
		t.Errorf("no stack in the output: %q", out.String())
	}
}
