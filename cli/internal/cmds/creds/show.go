package creds

import (
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	core "github.com/taseenb/abox/cli/internal/creds"
	"github.com/taseenb/abox/cli/internal/picker"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// ModelShow is model show's answer: a table of the roles with a model, then what needs doing.
type ModelShow struct {
	*core.ModelShow
}

// a result's lines go through the terminal-safe writer: no colour
var plain = ui.Paint{Plain: true}

// ModelShowAll is model show --all's answer: each installed harness's, by id.
type ModelShowAll struct {
	Harnesses []ModelShow `json:"harnesses"`
}

// Human: each harness's models under its name, the extensions' cost notice once (it is the box's).
func (a ModelShowAll) Human(w io.Writer, r *render.Renderer) {
	for i, s := range a.Harnesses {
		if i > 0 {
			fmt.Fprintln(w)
			shown := *s.ModelShow
			shown.CostNotice = ""
			s = ModelShow{&shown}
		}
		if s.HarnessID != "" {
			fmt.Fprintln(w, harnessTitle(s))
		}
		s.Human(w, r)
	}
}

// harnessTitle: "Name (id), for runs that name none" for the default harness, "Name (id)" for another.
func harnessTitle(s ModelShow) string {
	title := s.HarnessID
	if s.Harness != "" && s.Harness != s.HarnessID {
		title = s.Harness + " (" + s.HarnessID + ")"
	}
	if s.Default {
		title += ", for runs that name none"
	}
	return title
}

// setCommand: the model set command for this answer's harness: --harness ID for one beside the default.
func (s ModelShow) setCommand() string {
	if s.HarnessID != "" && !s.Default {
		return "sudo abox model set --harness " + s.HarnessID
	}
	return "sudo abox model set"
}

func (s ModelShow) Human(w io.Writer, r *render.Renderer) {
	width := 0
	if r != nil {
		width = r.Width
	}
	if len(s.Models) == 0 {
		if s.HarnessID != "" && !s.Default {
			fmt.Fprintln(w, "This harness has no model, so it runs nothing.")
		} else {
			fmt.Fprintln(w, "No model is configured, so no work will start.")
		}
		fmt.Fprintln(w, "Run "+s.setCommand()+" default <provider/model> to set one.")
	} else {
		t := ui.Table{Columns: []ui.Column{{Title: "ROLE"}, {Title: "MODEL", Flex: true}, {Title: "KEY"}, {Title: "$ IN/OUT", Right: true},
			{Title: "CONTEXT", Priority: 1}, {Title: "VARIANTS", Priority: 2}}}
		for _, m := range s.Models {
			t.Row(strings.TrimPrefix(m.Kind, "role "), m.Ref, keyWord(m.Sealed, m.SignIn), ShortPrice(m.Price),
				strings.TrimSuffix(picker.ContextText(m.Context), " context"), strings.Join(m.Variants, ", "))
		}
		_, _ = io.WriteString(w, t.Render(width, plain))
	}
	var notes []string
	for _, m := range s.Models {
		for _, n := range m.Notes {
			notes = append(notes, "! "+strings.TrimPrefix(n, "warning: "))
		}
		if id, _ := box.SplitModelRef(m.Ref); !m.Sealed && !m.SignIn {
			notes = append(notes, fmt.Sprintf("! %s has no key for %s. Run sudo abox provider login %s", id, strings.TrimPrefix(m.Kind, "role "), id))
		}
	}
	if len(s.Models) > 0 && !s.HasDefault {
		notes = append(notes, "! there is no default model. Run "+s.setCommand()+" default <provider/model>")
	}
	for _, n := range notes {
		fmt.Fprintln(w, n)
	}
	if s.CostNotice != "" {
		fmt.Fprintln(w, s.CostNotice)
	}
	if !s.HasSmall && len(s.Models) > 0 {
		fmt.Fprintln(w, "No small model: session titles use the default model.")
	}
}

// keyWord: a model's key as status says it: sealed, the harness's sign-in, or MISSING.
func keyWord(sealed, signIn bool) string {
	switch {
	case sealed:
		return "sealed"
	case signIn:
		return "sign-in"
	}
	return "MISSING"
}

var priceWords = regexp.MustCompile(`^\$(\S+) in / \$(\S+) out per 1M tokens$`)

// ShortPrice: "$4 in / $20 out per 1M tokens" as a table's "4/20" (per 1M tokens); other words ("no price") stay.
func ShortPrice(text string) string {
	if m := priceWords.FindStringSubmatch(text); m != nil {
		return m[1] + "/" + m[2]
	}
	return text
}
