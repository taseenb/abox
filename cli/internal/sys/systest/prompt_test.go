package systest

import (
	"errors"
	"fmt"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

func TestFakePrompterScriptsTheAnswers(t *testing.T) {
	p := &FakePrompter{Answers: []string{"alice", "s3cret"}}
	name, err := p.Ask("name? ")
	if err != nil || name != "alice" {
		t.Fatalf("%q %v", name, err)
	}
	pw, err := p.Password("password: ")
	if err != nil || string(pw.Reveal()) != "s3cret" || fmt.Sprint(pw) != "[redacted]" {
		t.Fatalf("%v %v", pw, err)
	}
	if _, err := p.Ask("more? "); !errors.Is(err, sys.ErrNoTerminal) {
		t.Fatalf("an empty script is sys.ErrNoTerminal: %v", err)
	}
	if len(p.Questions) != 3 || p.Questions[1] != "password: " {
		t.Fatalf("%v", p.Questions)
	}
}
