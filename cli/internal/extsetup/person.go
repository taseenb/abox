package extsetup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// The setup's seed: after the chosen steps, the setup's person read names who sets the box up. The flow offers to add
// them to the box's people list: a yes or no when the read names an id, else the login typed (empty skips). An id the
// box's list holds already (without case) asks nothing. The add is the core verb `people add NAME SOURCE:ID --yes`, run
// through the driver's Print as root, as a setup's then shows a core read. A refusal is shown and the setup goes on;
// without a terminal it adds nobody.

// Person: the person read's answer. An empty ID: the extension does not know who it is.
type Person struct {
	Source string `json:"source"`
	ID     string `json:"id"`
	Name   string `json:"name"`
}

const peopleTitle = "The people list"

// person reads the setup's person and offers to add them to the box's people list; only a cancel stops the setup.
func (f *Flow) person(ctx context.Context, read string) error {
	var a struct {
		Result Person `json:"result"`
	}
	if out, err := f.D.Read(ctx, ReadVerb(f.View.ID, read)); err == nil {
		_ = json.Unmarshal(out, &a) // an answer it cannot read names nobody: the flow asks
	}
	who := a.Result
	source := who.Source
	if !validLogin(source, "x") {
		source = f.View.ID
	}
	word := source // the people question's word: the manifest's name for its own source, else the source
	if source == f.View.ID && strings.TrimSpace(f.View.Name) != "" {
		word = strings.TrimSpace(f.View.Name)
	}
	listed := f.listed(ctx)
	login := strings.TrimSpace(who.ID)
	var err error
	if validLogin(source, login) {
		if listed[strings.ToLower(source+":"+login)] {
			return nil
		}
		yes := true
		err = f.D.Form(ctx, peopleTitle, ui.Field{Label: fmt.Sprintf("Add %s:%s to the people list so they can use /abox?", source, login),
			Confirm: &yes})
		if !yes {
			login = ""
		}
	} else {
		login, who.Name = "", ""
		err = f.D.Form(ctx, peopleTitle, ui.Field{Label: fmt.Sprintf("What is your %s login, to add you to the people list?", word),
			Placeholder: "Leave it empty to skip.", TextInput: &login, Check: func(s string) error {
				if s = strings.TrimSpace(s); s != "" && !validLogin(source, s) {
					return fmt.Errorf("it is not a %s login", word)
				}
				return nil
			}})
		login = strings.TrimSpace(login)
	}
	switch {
	case errors.Is(err, ui.ErrNoTerminal):
		return nil
	case err != nil:
		return err
	case login == "" || listed[strings.ToLower(source+":"+login)]:
		return nil
	}
	name := strings.TrimSpace(who.Name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 || !printable(name, false) || strings.HasPrefix(name, "-") || strings.Contains(name, ":") {
		name = login
	}
	id := source + ":" + login
	if err := f.D.Print(ctx, []string{"people", "add", name, id, "--yes"}); err != nil {
		fmt.Fprintf(f.Err, "abox: could not add %s to the people list (%v). Run %speople add %s %s to add them later\n",
			id, err, f.D.Hint(), render.ShellWord(name), id)
	}
	return nil
}

var sourcePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// validLogin: source:login is a person's id as the box takes it (box.ValidPersonID, which checks it again: a source of
// a-z, 0-9 and -, a login of 1 to 100 printable characters without spaces), and login cannot be read as a flag.
func validLogin(source, login string) bool {
	n := utf8.RuneCountInString(login)
	return sourcePattern.MatchString(source) && n >= 1 && n <= 100 && printable(login, true) && !strings.HasPrefix(login, "-")
}

// printable: s holds only printable characters, and no space when noSpace.
func printable(s string, noSpace bool) bool {
	return strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) || noSpace && r == ' ' }) < 0
}

// listed: the ids on the box's own people list (lower case); none when the box does not answer.
func (f *Flow) listed(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	data, err := f.D.Read(ctx, ReadVerb(f.View.ID, "people.list"))
	if err != nil {
		return out
	}
	var a struct {
		Result struct {
			Lists []struct {
				Project string `json:"project"`
				People  []struct {
					IDs []string `json:"ids"`
				} `json:"people"`
			} `json:"lists"`
		} `json:"result"`
	}
	if json.Unmarshal(data, &a) != nil {
		return out
	}
	for _, l := range a.Result.Lists {
		if l.Project != "" {
			continue
		}
		for _, p := range l.People {
			for _, id := range p.IDs {
				handle, _, _ := strings.Cut(strings.ToLower(id), "#") // without the account that it is fixed to
				out[handle] = true
			}
		}
	}
	return out
}
