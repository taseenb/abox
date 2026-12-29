package cli

import (
	"context"
	"fmt"
	"regexp"
	"slices"

	"github.com/taseenb/abox/cli/internal/flow"
)

// An extension may declare a command word (its manifest's commands). Neither this binary nor a client keeps a table of
// them: an outside extension may declare one. A first word that is no command, no group and no harness alias goes to
// the box (one lookup, Env.Word), which answers its installed extensions' words; with no box to ask (no -b, no
// default, this machine no box) it says the word is not abox's own and that an extension's word needs a box (a typo
// reads true too), and nothing reaches ssh.

var extWordPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,19}$`)

// extWord runs args (WORD [VERB] [FLAGS]) as an installed extension's word when there is a box to ask, and says the
// word is not abox's and an extension's needs a box when there is none; ok false leaves the usual unknown command (or the usual help).
func extWord(ctx context.Context, reg *Registry, e *Env, box string, args []string, help bool) (int, bool) {
	if e.Word == nil || len(args) == 0 || !extWordPattern.MatchString(args[0]) || reg.HasWord(args[0]) || knownAlias(args[0]) ||
		help && len(args) == 1 && args[0] == "all" {
		return 0, false
	}
	source := ""
	if box == "" && !e.OnABox() {
		if box, source = e.boxDefault(); box == "" {
			typed := args[0]
			if help {
				typed = "help " + typed
			}
			return report(e, nil, flow.Usagef("%s is not one of abox's commands. If an extension adds it, it needs a box. "+
				"Run abox -b BOX %s, or set ABOX_BOX, or run abox default NAME to set a default box", args[0], typed)), true
		}
	}
	if box != "" {
		if err := e.checkBox(box, source); err != nil {
			return report(e, nil, err), true
		}
		e.BoxChosen, e.BoxName, e.Render.Box = source, box, box
		switch source { // as run's: a default chose the box, so say which
		case sourceDotEnv:
			fmt.Fprintf(e.Err, "abox: box %s (%s)\n", box, source)
		case sourceDefault:
			fmt.Fprintf(e.Err, "abox: box %s (default)\n", box)
		}
		if e.DefaultBox != nil {
			def, _ := e.DefaultBox()
			e.Render.BoxIsDefault = def == box
		}
	}
	if err := e.Word(ctx, e, box, slices.Clone(args), help); err != nil {
		return report(e, nil, err), true
	}
	return 0, true
}
