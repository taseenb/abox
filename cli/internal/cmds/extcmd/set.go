package extcmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
)

// `ext set ID KEY=VALUE... [--unset KEY]...`: options changed in the admin's file through ext.add's plan and apply (as
// the web's dialog and `ext add ID --set`): each value typed by the manifest, checked against its schema, an unset one
// back to its default, the change shown, then plan and question.

type setRequest struct {
	yes   bool
	unset []string
}

func setCommand(client *remote.Client) *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "set"},
		Args:    "[ID] [KEY=VALUE...]",
		Summary: "change an extension's options and apply them",
		Long: "KEY may be dotted (llm.model). It shows the changes and the plan, then asks. With no KEY=VALUE, a terminal " +
			"gets a form.",
		Examples: []string{
			"abox ext set hindsight llm.reasoning=low --yes",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(fs *flag.FlagSet, r *setRequest) {
		fs.BoolVar(&r.yes, "yes", false, "apply without asking")
		fs.Func("unset", "`KEY` back to its default (repeatable)", func(s string) error {
			if s == "" || strings.Contains(s, "=") {
				return fmt.Errorf("--unset takes an option's KEY, not %q", s)
			}
			r.unset = append(r.unset, s)
			return nil
		})
	}, func(ctx context.Context, e *cli.Env, r *setRequest, args []string) (cli.Result, error) {
		usage := flow.Usagef("ext set takes an extension's id and at least one KEY=VALUE or --unset KEY")
		switch {
		case len(r.unset) > 0 && len(args) < 1:
			return nil, usage
		case len(args) < 2 && len(r.unset) == 0 && !cli.CanAsk(e): // on a terminal: the extension chosen, its options in a form
			return nil, usage
		case e.JSON && !r.yes:
			return nil, flow.Usagef("ext set --json needs --yes, because --json asks no questions")
		}
		var set []string
		if len(args) > 1 {
			set = args[1:]
		}
		for _, kv := range set {
			if key, _, ok := strings.Cut(kv, "="); !ok || key == "" {
				return nil, flow.Usagef("ext set takes KEY=VALUE, not %q", kv)
			}
		}
		if e.BoxName != "" {
			if client == nil {
				return nil, errors.New("this build cannot reach boxes")
			}
			words := append([]string(nil), args...)
			for _, key := range r.unset {
				words = append(words, "--unset", key)
			}
			if r.yes {
				words = append(words, "--yes")
			}
			return nil, forward(ctx, e, client, "set", words)
		}
		if err := e.Require(cli.NeedRoot, "ext set"); err != nil {
			return nil, err
		}
		id, err := chosen(ctx, e, args, usage, inConfig)
		if err != nil {
			return nil, err
		}
		return setOptions(ctx, e, r, id, set)
	})
}

// setOptions changes id's options (set; none: asked in a form) through ext.add's plan and apply, quiet.
func setOptions(ctx context.Context, e *cli.Env, r *setRequest, id string, set []string) (cli.Result, error) {
	v, err := view(ctx, e)
	if err != nil {
		return nil, err
	}
	m, err := known(v, "set", id)
	if err != nil {
		return nil, err
	}
	if !v.Config[id] {
		return nil, flow.Usagef("%s is not in %s. Run sudo abox ext add %s --set KEY=VALUE to add it with its options", id, v.File, id)
	}
	if len(set) == 0 && len(r.unset) == 0 {
		if set, err = askOptions(ctx, e, m, v.Options[id]); err != nil {
			return nil, err
		}
		if len(set) == 0 {
			fmt.Fprintf(e.Out, "nothing was changed, because %s's options already have these values\n", id)
			return nil, nil
		}
	}
	changes, err := optionChanges(m, v.Options[id], set, r.unset)
	if err != nil {
		return nil, flow.Usagef("ext set %s: %v", id, err)
	}
	q, done := e.Quiet()
	res, err := setPlanned(ctx, q, r, v, id, set, changes)
	return res, done(err)
}

func setPlanned(ctx context.Context, e *cli.Env, r *setRequest, v *extflow.View, id string, set []string, changes []optionChange) (cli.Result, error) {
	for _, c := range changes { // what changes: said, asked or not
		fmt.Fprintf(e.Out, "%s.%s: %s -> %s\n", id, c.key, c.old, c.new)
	}
	args := func(step, digest string) any {
		return ops.ExtAddArgs{ID: id, Step: step, Digest: digest, Set: set, Unset: r.unset}
	}
	var p *ops.Planned
	err := opverb.Waiting(e, "Planning the change", func() (err error) {
		p, err = planOf(ctx, e, "ext.add", args)
		return err
	})
	if err != nil {
		return nil, err
	}
	res, err := applyPlanned(ctx, e, "ext.add", args, p, r.yes, applyQuestion(fmt.Sprintf("nothing was set. %s did not change", v.File)),
		fmt.Sprintf("%s's options stay in %s. Run sudo abox config sync to try again", id, v.File))
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, nil
	}
	return &Changed{ID: id, Action: "set", Applied: res.Applied}, nil
}

type optionChange struct{ key, old, new string }

// optionChanges types each KEY=VALUE by m's options, checks them against m's schema, and says each change, an unset
// KEY's to its default.
func optionChanges(m *ext.Manifest, current map[string]any, set, unset []string) ([]optionChange, error) {
	if current == nil {
		current, _ = ext.Resolve(m.Options, nil, m.ID)
	}
	given := box.NewObject()
	var changes []optionChange
	for _, kv := range set {
		key, value, _ := strings.Cut(kv, "=")
		one := box.NewObject()
		if err := ext.SetOption(m, one, key, value); err != nil {
			return nil, err
		}
		if err := ext.SetOption(m, given, key, value); err != nil {
			return nil, err
		}
		changes = append(changes, optionChange{key: key, old: shown(at(current, key)), new: shown(at(plain(one), key))})
	}
	defaults, _ := ext.Resolve(m.Options, nil, m.ID)
	for _, key := range unset {
		if err := ext.UnsetOption(m, given, key); err != nil {
			return nil, err
		}
		to := shown(at(defaults, key))
		if at(defaults, key) != nil {
			to += " (its default)"
		}
		changes = append(changes, optionChange{key: key, old: shown(at(current, key)), new: to})
	}
	merged := without(merge(current, plain(given)), unset)
	if _, problems := ext.Resolve(m.Options, merged, m.ID); len(problems) > 0 {
		return nil, errors.New(strings.Join(problems, "; "))
	}
	return changes, nil
}

func plain(o *box.Object) map[string]any {
	var out map[string]any
	_ = json.Unmarshal(box.FormatCompact(o), &out)
	return out
}

func at(options map[string]any, key string) any {
	var v any = options
	for _, part := range strings.Split(key, ".") {
		obj, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = obj[part]
	}
	return v
}

// without: a copy of options with each dotted key removed.
func without(options map[string]any, keys []string) map[string]any {
	if len(keys) == 0 {
		return options
	}
	data, _ := json.Marshal(options)
	options = nil
	_ = json.Unmarshal(data, &options)
	for _, key := range keys {
		parent, last := options, key
		if i := strings.LastIndex(key, "."); i >= 0 {
			obj, ok := at(options, key[:i]).(map[string]any)
			if !ok {
				continue
			}
			parent, last = obj, key[i+1:]
		}
		delete(parent, last)
	}
	return options
}

func merge(base, over map[string]any) map[string]any {
	out := maps.Clone(base)
	if out == nil {
		out = map[string]any{}
	}
	for k, v := range over {
		if child, ok := v.(map[string]any); ok {
			if old, ok := out[k].(map[string]any); ok {
				out[k] = merge(old, child)
				continue
			}
		}
		out[k] = v
	}
	return out
}

// shown: an option's value as one JSON line ("(unset)"); options hold no secret (the schema refuses userinfo URLs).
func shown(v any) string {
	if v == nil {
		return "(unset)"
	}
	data, err := json.Marshal(v)
	if err != nil {
		return "?"
	}
	return render.Line(string(data))
}
