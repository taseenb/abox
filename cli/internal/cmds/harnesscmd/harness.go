// Package harnesscmd is `abox harness ...`: the box's default harness, its sign-in and admin tree.
package harnesscmd

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/render"
)

func Register(reg *cli.Registry) {
	reg.Add(defaultCommand(), statusCommand(), aliasCommand())
	// an alias is never one of abox's own command words: `ext validate` and an add check it
	ext.CoreWord = reg.HasWord
	for _, verb := range AuthVerbs {
		reg.Add(authCommand(verb))
	}
	reg.Add(filesCommand())
}

// defaultCommand: `abox harness default` names the box's default harness, the one of runs that name none; `abox harness
// default ID` makes ID that one, an installed harness's id or alias, through harness.default as the web's Settings
// does. Its words say what the default does and rank no harness.
func defaultCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"harness", "default"},
		Args:    "[ID]",
		Summary: "show or set the harness of runs that name none",
		Long:    "Sessions that name none use it too. ID must be installed, with a model.",
		Examples: []string{
			"abox harness default",
		},
		Where:  cli.OnBox,
		Remote: cli.RemoteInteractive,
		// from a client: its copy of config.json follows the change
		PullsConfig: true, ShowsWithoutArgs: true,
		// showing needs no root, setting does (opverb.Apply): from a client it runs with sudo
		SudoOnBox: true,
	}, func(fs *flag.FlagSet, yes *bool) {
		fs.BoolVar(yes, "yes", false, "apply without asking")
	}, func(ctx context.Context, e *cli.Env, yes *bool, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("harness default takes one harness id: %s", strings.Join(box.HarnessIDs(), ", "))
		}
		res, err := opverb.Do(ctx, e, "harness.show", ops.NoArgs{})
		if err != nil {
			return nil, err
		}
		show := res.(*ops.HarnessShow)
		if len(args) == 0 {
			return defaultShown{show}, nil
		}
		id, known := box.HarnessWord(args[0])
		if !known {
			return nil, flow.Usagef("%s is not a harness. The harnesses: %s", args[0], strings.Join(box.HarnessIDs(), ", "))
		}
		if id == show.Default {
			fmt.Fprintf(e.Out, "Runs that name no harness already use %s.\n", render.Line(show.NameOf(id)))
			return nil, nil
		}
		// before the question: a harness not installed is refused with its ext add, terminal or not
		if !show.Installed(id) {
			return nil, ops.NotInstalled(id)
		}
		if show.ModelOf(id) == "" { // as the default it would run nothing
			return nil, ops.NoModel(id)
		}
		stepArgs := func(step, digest string) any { return ops.HarnessDefaultArgs{ID: id, Step: step, Digest: digest} }
		c := opverb.Change{Verb: "harness default", Op: "harness.default", Args: stepArgs, Yes: *yes,
			Again: "harness default " + id + " --yes"}
		if err := opverb.CanApply(e, c); err != nil {
			return nil, err
		}
		ok, err := opverb.Apply(ctx, e, c)
		if err != nil || !ok {
			return nil, err
		}
		fmt.Fprintf(e.Out, "Runs that name no harness now use %s.\n", render.Line(show.NameOf(id)))
		return nil, nil
	})
}

// defaultShown: harness default without ID: the harness of runs that name none by its name, and each other installed one
// with the command that makes it that one.
type defaultShown struct{ *ops.HarnessShow }

func (s defaultShown) Human(w io.Writer, _ *render.Renderer) {
	if s.Default == "" {
		var ids []string
		for _, h := range s.Harnesses {
			ids = append(ids, render.BoxHint+"ext add "+h.ID)
		}
		fmt.Fprintf(w, "This box has no harness. Run %s to add one\n", strings.Join(ids, " or "))
		return
	}
	fmt.Fprintf(w, "Runs that name no harness use %s.\n", render.Line(s.NameOf(s.Default)))
	for _, h := range s.Harnesses {
		switch {
		case !h.Installed || h.Default:
		case h.Model == "":
			fmt.Fprintf(w, "%s is installed with no model, so it runs nothing. Run %smodel set --harness %s default <provider/model> to give it one\n",
				render.Line(s.NameOf(h.ID)), render.BoxHint, h.ID)
		default:
			fmt.Fprintf(w, "%s is installed. Run %sharness default %s to use it for them\n", render.Line(s.NameOf(h.ID)), render.BoxHint, h.ID)
		}
	}
}

func (s defaultShown) MarshalJSON() ([]byte, error) { return json.Marshal(s.HarnessShow) }
