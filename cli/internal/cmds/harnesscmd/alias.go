package harnesscmd

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
)

// The alias: `abox WORD login` is `abox harness login ID` on a box that holds the harness declaring WORD, the default
// or one beside it. The client forwards an unknown first word as `abox harness alias WORD VERB`; the box
// resolves it from the release's trusted manifests only (an outside extension never claims one, and none is a core
// word: ext.CoreWord). A harness the box does not hold answers with its add. A fixed table maps an alias's words to the
// role's verbs: the sign-in's (no arguments) and the admin tree's command (`abox WORD files edit agent x`).

// aliasVerbs: each alias word's role verb. list, new, edit and remove come after files (`abox WORD files VERB`): right
// after the alias they are reserved (box.ProjectReservedWords), and each is refused naming that form.
var aliasVerbs = map[string]string{"login": "login", "logout": "logout", "status": "status", "files": "files",
	"list": filesVerb, "new": filesVerb, "edit": filesVerb, "remove": filesVerb}

// filesVerb: a verb of the files command, typed without files.
const filesVerb = "files verb"

type aliasReq struct {
	hint string
}

func aliasCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"harness", "alias"},
		Args:    "WORD [VERB]",
		Summary: "a harness's alias word (abox WORD login is abox harness login on a box whose harness declares WORD)",
		Where:   cli.OnBox,
		Needs:   cli.NeedRoot | cli.NeedInstalled,
		Remote:  cli.RemoteInteractive,
		NoJSON:  true,
		Hidden:  true,
		// the client's own command, for hints the box prints straight to its terminal
		ClientHintFlag: "hint",
	}, func(fs *flag.FlagSet, r *aliasReq) {
		fs.StringVar(&r.hint, "hint", "", "the command that reaches this box from where it was typed (set by the client)")
	}, func(ctx context.Context, e *cli.Env, r *aliasReq, args []string) (cli.Result, error) {
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		hint := r.hint
		if hint == "" {
			hint = "sudo abox "
		}
		cat, _ := apply.Catalog(e.Session.FS, p.Tree, p)
		id, verb, rest, err := ResolveAlias(cat, apply.HarnessesAt(e.Session.FS, p), args, hint)
		if err != nil {
			return nil, err
		}
		if verb == SessionVerb {
			// a session is the visible verb's (abox WORD [UNIT]), which sends the person's identity first
			return nil, flow.Usagef("unknown command: harness alias %s. Run abox %s to open a session", strings.Join(args, " "), strings.Join(args, " "))
		}
		if verb == "files" { // the client sends harness files --alias WORD; this form is a hand-typed one
			return runFilesVerb(ctx, e, args[0]+" files", id, rest)
		}
		return nil, runAuth(ctx, e, verb, id)
	})
}

// OtherHarness: an alias of a harness the box does not hold (Word is ID's, named Name; NoHarness: the box holds none).
// Its error names the add, with the caller's hint.
type OtherHarness struct {
	Word, ID, Name, Hint string
	NoHarness            bool
}

func (o *OtherHarness) Error() string {
	if o.NoHarness {
		return fmt.Sprintf("This box has no harness. Run %sext add %s to add one", o.Hint, o.ID)
	}
	return fmt.Sprintf("%s belongs to %s, which is not installed on this box. Run %sext add %s to add it", o.Word, o.Name, o.Hint, o.ID)
}

// SessionVerb: ResolveAlias's answer for WORD alone or followed by a word that is no alias verb, or by a flag: a
// session (`abox WORD [UNIT] [FLAGS]`), whose arguments are the words after WORD.
const SessionVerb = "session"

// ResolveAlias: the harness WORD names (a trusted alias of one the box holds: harnesses, the default first), the role
// verb WORD VERB ARGS... names and the verb's arguments (an admin tree verb's only). WORD [UNIT] [FLAGS] is SessionVerb
// with the words after WORD. A harness the box does not hold is an *OtherHarness (hint: the command reaching the box).
func ResolveAlias(cat ext.Catalog, harnesses []string, args []string, hint string) (string, string, []string, error) {
	word := args[0]
	var owner *ext.Manifest
	for _, id := range cat.Harnesses() {
		if p := cat[id].HarnessProfile(); p.Alias == word && ext.Trusted(cat[id]) {
			owner = cat[id]
		}
	}
	if owner == nil {
		return "", "", nil, flow.Usagef("unknown command: %s", strings.Join(args, " "))
	}
	if !slices.Contains(harnesses, owner.ID) {
		return "", "", nil, &OtherHarness{Word: word, ID: owner.ID, Name: cmp.Or(owner.Name, owner.ID), Hint: hint,
			NoHarness: len(harnesses) == 0}
	}
	if len(args) < 2 || aliasVerbs[args[1]] == "" {
		return owner.ID, SessionVerb, args[1:], nil // abox WORD [UNIT] [FLAGS]: a session
	}
	verb := aliasVerbs[args[1]]
	if verb == filesVerb {
		return "", "", nil, flow.Usagef("unknown command: %s %s. Use abox %s files %s", word, args[1], word, args[1])
	}
	if len(args) > 2 && verb != "files" {
		return "", "", nil, flow.Usagef("unknown command: %s. Use abox %s login|logout|status|files", strings.Join(args, " "), word)
	}
	return owner.ID, verb, args[2:], nil
}
