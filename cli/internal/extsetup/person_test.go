package extsetup_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/extsetup"
	"github.com/taseenb/abox/cli/internal/ui"
)

const (
	alice    = `{"result": {"source": "github", "id": "alice", "name": "Alice"}}`
	noOne    = `{"result": {"lists": [{"people": [], "deployed": true}]}}`
	listedAs = `{"result": {"lists": [{"people": [{"name": "A", "ids": ["GitHub:Alice#1"]}], "deployed": true}]}}`
)

// seeded runs the token choice of a setup whose person is whoami (none when person is ""): who is the person read's
// answer ("" fails the read), list the box's people list; answers follow the choice's and the token's.
func seeded(t *testing.T, f *fake, person, who, list string, answers ...func([]ui.Field)) (string, error) {
	t.Helper()
	f.t = t
	f.reads = map[string]string{"ext op acme token_help": `{"result": {"lines": []}}`, "people list": list}
	if who != "" {
		f.reads["ext op acme whoami"] = who
	}
	f.answers = append([]func([]ui.Field){pick("A token"), func(fs []ui.Field) { *fs[0].TextInput = "fake_token" }}, answers...)
	v := acme(t)
	v.Setup.Person = person
	var out, errOut bytes.Buffer
	err := (&extsetup.Flow{View: v, D: f, Out: &out, Err: &errOut}).Run(context.Background())
	return errOut.String(), err
}

func printedWords(f *fake) []string {
	var out []string
	for _, v := range f.printed {
		out = append(out, strings.Join(v, " "))
	}
	return out
}

// An id the person read names: a yes or no (yes by default), then people add with its name, then the setup's read.
func TestTheSetupsPersonIsAdded(t *testing.T) {
	f := &fake{}
	_, err := seeded(t, f, "whoami", alice, noOne, func(fs []ui.Field) {
		if len(fs) != 1 || fs[0].Confirm == nil || !*fs[0].Confirm || fs[0].Label != "Add github:alice to the people list so they can use /abox?" {
			t.Fatalf("the question: %+v", fs)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := printedWords(f); strings.Join(got, "|") != "people add Alice github:alice --yes|ext op acme status" || f.titles[2] != "The people list" {
		t.Errorf("printed %q, titles %q", got, f.titles)
	}
}

// An id the box's list holds already (without case) asks nothing; a setup with no person reads and asks nothing.
func TestTheSetupsPersonListedOrUndeclaredAsksNothing(t *testing.T) {
	for person, list := range map[string]string{"whoami": listedAs, "": noOne} {
		f := &fake{}
		if _, err := seeded(t, f, person, alice, list); err != nil {
			t.Fatal(err)
		}
		if got := printedWords(f); strings.Join(got, "|") != "ext op acme status" || len(f.titles) != 2 {
			t.Errorf("%q: printed %q, titles %q", person, got, f.titles)
		}
	}
}

// No id: the login is asked (the extension's id as the source when the answer names none), checked, and an empty
// answer skips.
func TestTheSetupsPersonIsTypedOrSkipped(t *testing.T) {
	for typed, want := range map[string]string{" bob ": "people add bob acme:bob --yes|ext op acme status", "": "ext op acme status"} {
		f := &fake{}
		_, err := seeded(t, f, "whoami", `{"result": {}}`, noOne, func(fs []ui.Field) {
			if len(fs) != 1 || fs[0].TextInput == nil || fs[0].Label != "What is your acme login, to add you to the people list?" ||
				fs[0].Placeholder != "Leave it empty to skip." {
				t.Fatalf("the question: %+v", fs)
			}
			if fs[0].Check("two words") == nil || fs[0].Check("-flag") == nil || fs[0].Check("") != nil || fs[0].Check("bob") != nil {
				t.Error("the login's check")
			}
			*fs[0].TextInput = typed
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := printedWords(f); strings.Join(got, "|") != want {
			t.Errorf("%q: printed %q", typed, got)
		}
	}
}

// A refused add is shown with the command that adds them later, and the setup goes on to its read.
func TestTheSetupsRefusedAddGoesOn(t *testing.T) {
	f := &fake{printErr: errors.New("the list is refused")}
	errOut, err := seeded(t, f, "whoami", alice, noOne, func([]ui.Field) {})
	if err != nil {
		t.Fatal(err)
	}
	want := "abox: could not add github:alice to the people list (the list is refused). Run abox -b my-box people add Alice github:alice to add them later\n"
	if errOut != want || len(f.printed) != 2 {
		t.Errorf("err %q, printed %q", errOut, f.printed)
	}
}

// Without a terminal (and a person read that fails) the flow adds nobody and goes on.
func TestTheSetupsPersonWithoutATerminalAddsNobody(t *testing.T) {
	f := &fake{noTerminal: true}
	if _, err := seeded(t, f, "whoami", "", noOne); err != nil {
		t.Fatal(err)
	}
	if got := printedWords(f); strings.Join(got, "|") != "ext op acme status" {
		t.Errorf("printed %q", got)
	}
}
