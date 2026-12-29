package extcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// A verb not given its extension asks for it on a terminal (cli.Need): the box's own, which a client's ssh -t makes its
// own terminal (a client forwards the verb without the word only when it can ask, cli.CanAsk). Without a terminal each
// keeps its usage error.

// chosen is the extension a verb names in args[0], or the one chosen among those of the box's list keep admits.
func chosen(ctx context.Context, e *cli.Env, args []string, usage error, keep func(extflow.Entry, *extflow.View) bool) (string, error) {
	return cli.Need(ctx, e, args, 0, "extension", usage, func() ([]ui.Item, error) {
		v, err := view(ctx, e)
		if err != nil {
			return nil, err
		}
		var items []ui.Item
		for _, x := range v.List().Extensions {
			if keep(x, v) {
				items = append(items, ui.Item{Name: x.ID, Note: entryNote(x)})
			}
		}
		return items, nil
	})
}

// entryNote: an extension's line in a choice: its name and state (an available one: its description) and its risk.
func entryNote(x extflow.Entry) string {
	words := []string{x.Name}
	if x.State() == "available" && x.Description != "" {
		words[0] = x.Name + ": " + x.Description
	} else if x.Installed != "" {
		words = append(words, x.Installed+" "+x.State())
	} else {
		words = append(words, x.State())
	}
	if x.Risk != nil {
		words = append(words, "risk "+x.RiskWord())
	}
	return render.Line(strings.Join(words, " · "))
}

// The lists each verb chooses from.
var (
	// addable: abox's own extensions, neither installed nor in the configuration
	addable = func(x extflow.Entry, _ *extflow.View) bool {
		return x.Origin == ext.OriginAbox && x.State() == "available"
	}
	// inConfig: in the admin's configuration (ext set)
	inConfig = func(x extflow.Entry, v *extflow.View) bool { return v.Config[x.ID] }
	// held: installed or in the configuration (ext remove)
	held = func(x extflow.Entry, v *extflow.View) bool { return v.Holds(x.ID) }
	// purgeable: what remove takes, and a removed one's kept data
	purgeable = func(x extflow.Entry, v *extflow.View) bool {
		_, kept := v.Kept[x.ID]
		return v.Holds(x.ID) || kept
	}
	// outsideInstalled: an outside extension installed (ext update)
	outsideInstalled = func(x extflow.Entry, v *extflow.View) bool {
		_, installed := v.State[x.ID]
		return installed && x.Origin == ext.OriginOutside
	}
)

// installedWith is the chosen installed extension (args[0] when given) whose manifest has what has says.
func installedWith(ctx context.Context, e *cli.Env, args []string, usage error, has func(*ext.Manifest) bool) (string, error) {
	return cli.Need(ctx, e, args, 0, "extension", usage, func() ([]ui.Item, error) {
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		var items []ui.Item
		for _, id := range installedIDs(e, p) {
			if m := ops.InstalledManifest(e.FS, p, id); m != nil && has(m) {
				items = append(items, ui.Item{Name: id, Note: render.Line(m.Name + " " + m.Version)})
			}
		}
		return items, nil
	})
}

func installedIDs(e *cli.Env, p box.Paths) []string {
	data, err := e.FS.ReadFile(p.Instance)
	if err != nil {
		return nil
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return nil
	}
	state, err := ext.StateOf(in)
	if err != nil {
		return nil
	}
	return slices.Sorted(maps.Keys(state))
}

// optionForm is the extension's options as a form's fields (each holding its current value) and changed, the KEY=VALUE
// words of the answers that differ from it: an enum is a radio, a boolean a yes or no, a number or a string a line of
// text (checked by its format), an object's properties each a field of their own, an object with none its JSON.
func optionForm(m *ext.Manifest, current map[string]any) (fields []ui.Field, changed func() []string) {
	var answers []func() (string, bool)
	var walk func(options map[string]ext.Option, prefix string)
	walk = func(options map[string]ext.Option, prefix string) {
		for _, name := range slices.Sorted(maps.Keys(options)) {
			o, key := options[name], prefix+name
			now := at(current, key)
			switch {
			case o.Type == "object" && len(o.Properties) > 0:
				walk(o.Properties, key+".")
			case len(o.Enum) > 0:
				f, answer := enumField(key, o, now)
				fields, answers = append(fields, f), append(answers, answer)
			case o.Type == "boolean":
				on, _ := now.(bool)
				was := on
				fields = append(fields, ui.Field{Label: key, Confirm: &on})
				answers = append(answers, func() (string, bool) { return key + "=" + strconv.FormatBool(on), on != was })
			default:
				f, answer := textField(key, o, now)
				fields, answers = append(fields, f), append(answers, answer)
			}
		}
	}
	walk(m.Options, "")
	return fields, func() []string {
		var set []string
		for _, a := range answers {
			if kv, ok := a(); ok {
				set = append(set, kv)
			}
		}
		return set
	}
}

// unset is an enum's choice that leaves an unset option unset.
const unset = "(unset)"

func enumField(key string, o ext.Option, now any) (ui.Field, func() (string, bool)) {
	var choices []string
	if now == nil {
		choices = append(choices, unset)
	}
	for _, v := range o.Enum {
		choices = append(choices, scalarWord(v))
	}
	was := unset
	if now != nil {
		was = scalarWord(now)
	}
	answer := was
	return ui.Field{Label: key, Radio: &answer, Options: choices}, func() (string, bool) {
		return key + "=" + answer, answer != was && answer != unset
	}
}

func textField(key string, o ext.Option, now any) (ui.Field, func() (string, bool)) {
	was := ""
	switch {
	case now == nil:
	case o.Type == "object":
		data, _ := json.Marshal(now)
		was = string(data)
	default:
		was = scalarWord(now)
	}
	text := was
	f := ui.Field{Label: key, TextInput: &text, Placeholder: cut(o.Description, 60), Check: func(s string) error {
		if s == was {
			return nil
		}
		return checkOption(o, s)
	}}
	return f, func() (string, bool) { return key + "=" + text, text != was }
}

// checkOption: a typed answer as ext.SetOption types it, and its format's rule.
func checkOption(o ext.Option, s string) error {
	switch o.Type {
	case "number":
		n, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return errors.New("enter a number")
		}
		if f, ok := ext.Formats[o.Format]; ok && !f.OK(json.Number(strconv.FormatFloat(n, 'f', -1, 64))) {
			return errors.New(f.Words)
		}
	case "object":
		doc, err := box.ParseDoc([]byte(s))
		if _, ok := doc.(*box.Object); err != nil || !ok {
			return errors.New("a JSON object")
		}
	default:
		if f, ok := ext.Formats[o.Format]; ok && !f.OK(s) {
			return errors.New(f.Words)
		}
	}
	return nil
}

// scalarWord: an option's value as KEY=VALUE writes it.
func scalarWord(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// askOptions asks id's options on e's terminal (its current values the defaults): the KEY=VALUE words that changed.
func askOptions(ctx context.Context, e *cli.Env, m *ext.Manifest, current map[string]any) ([]string, error) {
	if current == nil {
		current, _ = ext.Resolve(m.Options, nil, m.ID)
	}
	fields, changed := optionForm(m, current)
	if len(fields) == 0 {
		return nil, flow.Usagef("%s has no options to set", m.ID)
	}
	if err := cli.Form(ctx, e, "Options of "+m.ID, fields...); err != nil {
		return nil, err
	}
	return changed(), nil
}
