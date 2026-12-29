package life

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// askTries: the answers the harness questions take before the install stops (a terminal that sends empty lines).
const askTries = 5

// harnessChoice: one line of the install's harness question.
type harnessChoice struct{ id, name, about string }

// askHarnesses: on a terminal, the install of a new box (no --harness, no deployed configuration) asks which
// harnesses to run, by their names' order, none chosen for the person, at least one; with two or more, which one a run
// uses when its /abox line names none. The answers become --harness ID,ID's: the run's harness first.
// With no terminal it asks nothing, and the install adds install.json's fallback.
func (in *Install) askHarnesses() error {
	o := &in.Opts
	if o.Harness != "" || !in.asks() {
		return nil
	}
	cat, problems := apply.Catalog(in.S.FS, in.Src, in.p)
	if problems != nil {
		return nil // harness() says them
	}
	installs, problems := apply.Installs(in.S.FS, in.Src, cat)
	if problems != nil || len(installs.Harnesses()) < 2 || in.boxHarness(cat) != "" || in.configured() {
		return nil
	}
	var choices []harnessChoice
	for _, id := range installs.Harnesses() {
		choices = append(choices, harnessChoice{id: id, name: cmpName(cat[id], id), about: installs.HarnessAbout(id)})
	}
	slices.SortStableFunc(choices, func(a, b harnessChoice) int { return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)) })

	chosen, err := in.askChoices("Which harnesses should the box run?", choices, true)
	if err != nil || chosen == nil {
		return err
	}
	runs := chosen[0]
	if len(chosen) > 1 {
		one, err := in.askChoices("Which harness should a run use when its /abox line names none?", chosen, false)
		if err != nil || one == nil {
			return err
		}
		runs = one[0]
	}
	o.Harness = runs.id
	for _, c := range chosen {
		if c.id != runs.id {
			o.Harnesses = append(o.Harnesses, c.id)
		}
	}
	in.hs = nil
	return nil
}

// askChoices asks title over the numbered choices until an answer names them (many: one or more, else one), at most
// askTries times. nil and no error: the terminal went away (the fallback).
func (in *Install) askChoices(title string, choices []harnessChoice, many bool) ([]harnessChoice, error) {
	var list strings.Builder
	list.WriteString(title + "\n")
	width := 0
	for _, c := range choices {
		width = max(width, len(c.name))
	}
	for i, c := range choices {
		line := fmt.Sprintf("  %d. %s", i+1, c.name)
		if many && c.about != "" {
			line = fmt.Sprintf("  %d. %-*s  %s", i+1, width, c.name, c.about)
		}
		list.WriteString(line + "\n")
	}
	prompt := "Type a number: "
	if many {
		prompt = "Type one number or more, such as 1 or 1,2: "
	}
	said := ""
	for range askTries {
		answer, err := in.Prompt.Ask(said + list.String() + prompt)
		switch {
		case errors.Is(err, sys.ErrNoTerminal):
			return nil, nil
		case errors.Is(err, sys.ErrNoInput):
			return nil, noHarnessChosen(choices)
		case err != nil:
			return nil, err
		}
		picked, why := pickChoices(answer, choices)
		switch {
		case why == "" && len(picked) > 1 && !many:
			said = "Choose one harness.\n"
		case why == "":
			return picked, nil
		default:
			said = why + "\n"
		}
	}
	return nil, noHarnessChosen(choices)
}

// pickChoices reads an answer: numbers, names or ids, by commas or spaces, each once; why says what is wrong. The
// picked keep the choices' order (the names'), whatever order the answer named them in. The answer splits on commas
// first: a part that is a whole name or id, its spaces aside, is one word (a name with a space); any other
// part splits on spaces and tabs.
func pickChoices(answer string, choices []harnessChoice) ([]harnessChoice, string) {
	var words []string
	for _, part := range strings.Split(answer, ",") {
		whole := strings.Join(strings.Fields(part), " ")
		if slices.ContainsFunc(choices, func(c harnessChoice) bool { return strings.EqualFold(whole, c.id) || strings.EqualFold(whole, c.name) }) {
			words = append(words, whole)
			continue
		}
		words = append(words, strings.Fields(part)...)
	}
	if len(words) == 0 {
		return nil, "Choose at least one harness, by its number."
	}
	named := make([]bool, len(choices))
	for _, w := range words {
		i, err := strconv.Atoi(w)
		if err != nil {
			i = slices.IndexFunc(choices, func(c harnessChoice) bool {
				return strings.EqualFold(w, c.id) || strings.EqualFold(w, c.name)
			}) + 1
		}
		if i < 1 || i > len(choices) {
			return nil, fmt.Sprintf("%s is not one of the numbers 1 to %d.", w, len(choices))
		}
		named[i-1] = true
	}
	var picked []harnessChoice
	for i, c := range choices {
		if named[i] {
			picked = append(picked, c)
		}
	}
	return picked, ""
}

// noHarnessChosen: the install stops, naming the way to choose without a question.
func noHarnessChosen(choices []harnessChoice) error {
	ids := make([]string, 0, len(choices))
	for _, c := range choices {
		ids = append(ids, c.id)
	}
	return fmt.Errorf("no harness was chosen. Run the install again and choose one, or pass --harness %s", strings.Join(ids, ","))
}

// cmpName: a manifest's name, else its id.
func cmpName(m *ext.Manifest, id string) string {
	if m != nil && m.Name != "" {
		return m.Name
	}
	return id
}
