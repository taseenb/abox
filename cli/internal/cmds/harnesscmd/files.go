package harnesscmd

import (
	"context"
	"flag"
	"fmt"
	"slices"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// The admin tree's verbs: `abox harness files [list|new|edit|remove] [KIND] [NAME] [--harness ID]` list and edit the
// admin's files of a harness as its manifest's admin block declares (adminfiles.Tree), checked as the apply checks
// them: the harness --harness names, else the default when it keeps files, else the installed one that does. list is
// the verb when none is given. An alias's form is `abox WORD files ...`: the client sends `harness files --alias WORD
// ...`, and the box checks the word names a harness it holds.

// FilesVerbs: the files command's verbs, list first.
var FilesVerbs = []string{"list", "new", "edit", "remove"}

// filesRun: each verb's work on the tree, its hints naming the tree's word.
var filesRun = map[string]func(ctx context.Context, e *cli.Env, t *adminfiles.Tree, args []string) (cli.Result, error){
	"list": runList, "new": runNew, "edit": runEdit, "remove": runRemove,
}

type filesReq struct{ alias, harness string }

func filesCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:     []string{"harness", "files"},
		Args:     "[list|new|edit|remove] [KIND] [NAME]",
		Summary:  "list or change your files for a harness",
		Long:     "Your files are in ~/.abox/DIR. abox checks and applies each change after asking.",
		Examples: []string{"abox harness files new agent reviewer"},
		Where:    cli.OnBox,
		Remote:   cli.RemoteInteractive,
		// new and edit open an editor on the box; list (with --json too) and remove run without a terminal
		TerminalOnly: "It opens an editor. Run it from a terminal, without --json or ABOX_NON_INTERACTIVE=1",
		TerminalOnlyWords: func(words []string) bool {
			return len(words) > 0 && (words[0] == "new" || words[0] == "edit")
		},
	}, func(fs *flag.FlagSet, r *filesReq) {
		fs.StringVar(&r.harness, "harness", "", "the harness `ID` or alias (else the box's, or the one with files)")
		fs.StringVar(&r.alias, "alias", "", cli.HiddenFlag+"the harness's alias word the command was given as (abox WORD files)")
	}, func(ctx context.Context, e *cli.Env, r *filesReq, args []string) (cli.Result, error) {
		word, harness := "harness files", r.harness
		if r.alias != "" {
			if r.harness != "" {
				return nil, flow.Usagef("abox %s files takes no --harness: %s names the harness", r.alias, r.alias)
			}
			p, err := e.BoxPaths(ctx, true)
			if err != nil {
				return nil, err
			}
			cat, _ := apply.Catalog(e.Session.FS, p.Tree, p)
			id, _, _, err := ResolveAlias(cat, apply.HarnessesAt(e.Session.FS, p), []string{r.alias, "files"}, "sudo abox ")
			if err != nil {
				return nil, err
			}
			word, harness = r.alias+" files", id
		}
		return runFilesVerb(ctx, e, word, harness, args)
	})
}

// runFilesVerb: [list|new|edit|remove] [KIND] [NAME] on harness's tree (LocateTree's choice), its hints naming word.
func runFilesVerb(ctx context.Context, e *cli.Env, word, harness string, args []string) (cli.Result, error) {
	verb, rest := "list", args
	if len(args) > 0 {
		if !slices.Contains(FilesVerbs, args[0]) {
			return nil, flow.Usagef("%s takes list, new, edit or remove, then KIND and NAME", word)
		}
		verb, rest = args[0], args[1:]
	}
	if verb != "list" && e.JSON {
		return nil, flow.Usagef("--json goes with %s list only", word)
	}
	t, err := adminfiles.LocateTree(ctx, &e.Env, word, harness)
	if err != nil {
		return nil, err
	}
	return filesRun[verb](ctx, e, t, rest)
}

func runList(_ context.Context, _ *cli.Env, t *adminfiles.Tree, args []string) (cli.Result, error) {
	if len(args) != 0 {
		return nil, flow.Usagef("%s list takes no other words", t.Word)
	}
	return t.List()
}

// kindAndName: a verb's KIND and NAME (KindAndName's checks), those missing asked on a terminal: the kind among those the
// verb takes, the name among that kind's pieces, or typed for a new one; without a terminal args as they are.
func kindAndName(ctx context.Context, e *cli.Env, t *adminfiles.Tree, verb string, args []string) (string, string, error) {
	if len(args) < 2 && cli.CanAsk(e) {
		var err error
		if args, err = askPiece(ctx, e, t, verb, args); err != nil {
			return "", "", err
		}
	}
	return t.KindAndName(verb, args)
}

func askPiece(ctx context.Context, e *cli.Env, t *adminfiles.Tree, verb string, args []string) ([]string, error) {
	kinds := t.VerbKinds(verb)
	if len(args) == 1 && !slices.Contains(kinds, args[0]) {
		return args, nil // not a kind: KindAndName says why
	}
	kind, err := cli.Need(ctx, e, args, 0, "kind", nil, func() ([]ui.Item, error) {
		var items []ui.Item
		for _, k := range kinds {
			note := "one file: " + t.Files[k]
			if !t.Single(k) {
				note = k + "s/NAME" + t.Exts[k][0]
			}
			items = append(items, ui.Item{Name: k, Note: render.Line(note)})
		}
		return items, nil
	})
	if err != nil {
		return nil, err
	}
	if t.Single(kind) {
		return []string{kind}, nil
	}
	if verb == "new" {
		name := ""
		err := cli.Form(ctx, e, "A new "+kind, ui.Field{Label: "Name", TextInput: &name, Placeholder: "lowercase letters, digits and dashes",
			Check: func(s string) error {
				if _, _, err := t.KindAndName(verb, []string{kind, s}); err != nil {
					return err
				}
				if t.Has(kind, s) {
					return fmt.Errorf("you have a %s %s already", kind, s)
				}
				return nil
			}})
		return []string{kind, name}, err
	}
	name, err := cli.Need(ctx, e, nil, 0, kind, nil, func() ([]ui.Item, error) {
		names, err := t.Names(kind)
		var items []ui.Item
		for _, n := range names {
			items = append(items, ui.Item{Name: n, Note: render.Line(t.Rel(kind, n))})
		}
		return items, err
	})
	return []string{kind, name}, err
}

func runNew(ctx context.Context, e *cli.Env, t *adminfiles.Tree, args []string) (cli.Result, error) {
	kind, name, err := kindAndName(ctx, e, t, "new", args)
	if err != nil {
		return nil, err
	}
	if t.Has(kind, name) {
		return nil, fmt.Errorf("you have a %s %s already. Run abox %s edit %s %s to change it", kind, name, t.Word, kind, name)
	}
	skel, err := t.Skeleton(kind, name)
	if err != nil {
		return nil, err
	}
	return nil, (&adminfiles.Flow{Env: &e.Env, Admin: t.Admin}).Run(ctx, t.Target(kind, name, skel))
}

func runEdit(ctx context.Context, e *cli.Env, t *adminfiles.Tree, args []string) (cli.Result, error) {
	kind, name, err := kindAndName(ctx, e, t, "edit", args)
	if err != nil {
		return nil, err
	}
	var initial []byte
	switch {
	case t.Single(kind):
		if initial, err = t.Skeleton(kind, name); err != nil {
			return nil, err
		}
	case !t.Has(kind, name):
		return nil, fmt.Errorf("you have no %s %s. Run abox %s new %s %s to add it", kind, name, t.Word, kind, name)
	}
	return nil, (&adminfiles.Flow{Env: &e.Env, Admin: t.Admin}).Run(ctx, t.Target(kind, name, initial))
}

func runRemove(ctx context.Context, e *cli.Env, t *adminfiles.Tree, args []string) (cli.Result, error) {
	kind, name, err := kindAndName(ctx, e, t, "remove", args)
	if err != nil {
		return nil, err
	}
	paths := t.Paths(kind, name)
	if len(paths) == 0 {
		return nil, fmt.Errorf("you have no %s %s. Run abox %s to see yours", kind, name, t.Word)
	}
	return nil, (&adminfiles.Flow{Env: &e.Env, Admin: t.Admin}).Remove(ctx, adminfiles.Removal{Paths: paths,
		LockID: t.LockID(kind, name), What: kind + " " + name})
}
