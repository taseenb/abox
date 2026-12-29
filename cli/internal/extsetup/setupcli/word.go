package setupcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extsetup"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// Word: one installed extension's declared word, as the box answers `abox ext words --json`: its verbs, the args each
// verb's op declares (a flag each, and the form's checks), and whether it declares a setup.
type Word struct {
	ID      string                          `json:"id"`
	Word    string                          `json:"word"`
	Summary string                          `json:"summary"`
	Default string                          `json:"default,omitempty"`
	Verbs   map[string]ext.Verb             `json:"verbs"`
	Setup   bool                            `json:"setup"`
	OpArgs  map[string]map[string]ext.OpArg `json:"op_args"`
}

// Words: `abox ext words`, the installed extensions' words.
type Words struct {
	Words []Word `json:"words"`
}

// WordOf: m's word (m declares commands).
func WordOf(m *ext.Manifest) Word {
	c := m.Commands
	w := Word{ID: m.ID, Word: c.Word, Summary: c.Summary, Default: c.Default, Verbs: c.Verbs, Setup: m.Setup != nil,
		OpArgs: map[string]map[string]ext.OpArg{}}
	if w.Verbs == nil {
		w.Verbs = map[string]ext.Verb{}
	}
	for _, v := range c.Verbs {
		if v.Op != "" {
			args := m.Ops[v.Op].Args
			if args == nil {
				args = map[string]ext.OpArg{}
			}
			w.OpArgs[v.Op] = args
		}
	}
	return w
}

func (l *Words) Human(w io.Writer, _ *render.Renderer) {
	if len(l.Words) == 0 {
		fmt.Fprintln(w, "no installed extension adds a command")
		return
	}
	for _, x := range l.Words {
		fmt.Fprintln(w, render.Line(fmt.Sprintf("%s  %s (extension %s; verbs: %s)", x.Word, x.Summary, x.ID, strings.Join(x.verbs(), ", "))))
	}
}

func (w *Word) verbs() []string {
	if len(w.Verbs) == 0 {
		return []string{"none"}
	}
	return slices.Sorted(maps.Keys(w.Verbs))
}

// RunWords is the CLI's Env.Word: one lookup of the box's words (`ext words --json`, over ssh or as this abox's child),
// then the word's verb against that box. ask: the forms' asker (nil: the terminal).
func RunWords(client *remote.Client, ask func(ctx context.Context, e *cli.Env, title string, fields ...ui.Field) error) func(context.Context, *cli.Env, string, []string, bool) error {
	return func(ctx context.Context, e *cli.Env, name string, args []string, help bool) error {
		b := &Box{Client: client, Env: e, Ask: ask}
		if name != "" {
			rb, err := client.Box(name)
			if err != nil {
				return flow.Usagef("%v", err)
			}
			b.Box = rb
		}
		out, err := b.readWords(ctx)
		if err != nil {
			return fmt.Errorf("%s is not one of abox's own commands, and %s did not answer which commands its extensions add: %v",
				args[0], b.Where(), err)
		}
		var list Words
		if err := json.Unmarshal(out, &list); err != nil {
			return fmt.Errorf("the box's answer to `abox ext words` is not what this client expects: %w", err)
		}
		i := slices.IndexFunc(list.Words, func(w Word) bool { return w.Word == args[0] })
		if i < 0 {
			var known []string
			for _, w := range list.Words {
				known = append(known, w.Word)
			}
			if len(known) == 0 {
				return flow.Usagef("unknown command: %s. No extension on %s adds a command, and abox help lists abox's own", args[0], b.Where())
			}
			return flow.Usagef("unknown command: %s. The extensions on %s add %s, and abox help lists abox's own", args[0], b.Where(), strings.Join(known, ", "))
		}
		w := list.Words[i]
		b.ID = w.ID
		rest := args[1:]
		if help || slices.ContainsFunc(rest, func(a string) bool { return a == "-h" || a == "--help" || a == "help" && len(rest) == 1 }) {
			w.writeHelp(e.Out)
			return nil
		}
		if name == "" {
			if err := e.Require(cli.NeedRoot|cli.NeedInstalled, w.Word); err != nil {
				return err
			}
		}
		return w.run(ctx, b, rest)
	}
}

// writeHelp: the word, its default, then each verb with its flags.
func (w *Word) writeHelp(out io.Writer) {
	fmt.Fprintln(out, render.Line(fmt.Sprintf("abox %s: %s (extension %s)", w.Word, w.Summary, w.ID)))
	fmt.Fprintln(out)
	fmt.Fprintf(out, "usage: abox %s [VERB] [FLAGS]\n", w.Word)
	if w.Default != "" {
		fmt.Fprintf(out, "  abox %s alone runs %s\n", w.Word, strings.Join(extsetup.ReadVerb(w.ID, w.Default), " "))
	}
	if len(w.Verbs) == 0 {
		return
	}
	fmt.Fprintln(out, "\nverbs:")
	for _, name := range slices.Sorted(maps.Keys(w.Verbs)) {
		v := w.Verbs[name]
		line := fmt.Sprintf("  %s  %s", name, v.Summary)
		if flags := w.flagWords(v); len(flags) > 0 {
			line += " (" + strings.Join(flags, " ") + ")"
		}
		fmt.Fprintln(out, render.Line(line))
	}
}

// flagWords: a verb's flags as typed (--app-id VALUE, --key PATH); a secret with no file is asked on a terminal only.
func (w *Word) flagWords(v ext.Verb) []string {
	var out []string
	specs := w.OpArgs[v.Op]
	for _, k := range slices.Sorted(maps.Keys(specs)) {
		if _, fixed := v.Args[k]; fixed {
			continue
		}
		switch spec := specs[k]; {
		case v.Files[k] != "":
			out = append(out, "--"+v.Files[k]+" PATH")
		case spec.Type == "secret":
			out = append(out, k+" asked on a terminal")
		case spec.Type == "boolean":
			out = append(out, "--"+ext.VerbFlag(v, k))
		default:
			out = append(out, "--"+ext.VerbFlag(v, k)+" "+strings.ToUpper(k))
		}
	}
	return out
}

// run: the word alone (or with flags only) its default read; a setup verb the setup flow; an op verb its op, the fixed
// args, the flags' args, a file read here and sent on standard input, what is missing asked on a terminal.
func (w *Word) run(ctx context.Context, b *Box, rest []string) error {
	e := b.Env
	if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
		if w.Default == "" {
			return flow.Usagef("abox %s needs a verb: %s. Run abox help %s", w.Word, strings.Join(w.verbs(), ", "), w.Word)
		}
		return b.Print(ctx, append(extsetup.ReadVerb(w.ID, w.Default), rest...))
	}
	verb := rest[0]
	v, ok := w.Verbs[verb]
	if !ok {
		return flow.Usagef("abox %s has no verb %s. Its verbs: %s. Run abox help %s", w.Word, verb, strings.Join(w.verbs(), ", "), w.Word)
	}
	if v.Setup {
		if len(rest) > 1 {
			return flow.Usagef("abox %s %s takes no flags: it asks its questions", w.Word, verb)
		}
		view, err := b.Load(ctx)
		if err != nil {
			return err
		}
		if view.Setup != nil && !cli.CanAsk(e) && b.Ask == nil {
			return flow.Usagef("abox %s %s asks its questions on a terminal. Without one, run %sext ops %s to see the "+
				"operations it runs", w.Word, verb, b.Hint(), w.ID)
		}
		return (&extsetup.Flow{View: view, D: b, Out: e.Out, Err: e.Err}).Run(ctx)
	}
	specs := w.OpArgs[v.Op]
	given, err := w.flags(v, verb, rest[1:], specs)
	if err != nil {
		return err
	}
	st := ext.SetupStep{Op: v.Op, Args: v.Args, Files: v.Files}
	var missing []string
	for _, k := range slices.Sorted(maps.Keys(specs)) {
		if _, fixed := v.Args[k]; fixed {
			continue
		}
		st.Ask = append(st.Ask, k)
		if _, ok := given[k]; !ok {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 && !cli.CanAsk(e) && b.Ask == nil {
		return flow.Usagef("abox %s %s needs %s, asked on a terminal. Without one, give its flags: abox help %s",
			w.Word, verb, strings.Join(missing, ", "), w.Word)
	}
	f := &extsetup.Flow{View: extsetup.View{ID: w.ID, Ops: []extsetup.Op{{Name: ext.OpName(w.ID, v.Op), Specs: specs}}}, D: b, Out: e.Out, Err: e.Err}
	return f.RunOp(ctx, st, given)
}

// flags: the verb's flags (--FLAG VALUE, --FLAG=VALUE, a boolean's --FLAG alone) as its op's args. A secret has a flag
// only when files names it (its file's path); a secret's value is never a word on the command line.
func (w *Word) flags(v ext.Verb, verb string, rest []string, specs map[string]ext.OpArg) (map[string]string, error) {
	byFlag := map[string]string{}
	for k, spec := range specs {
		if _, fixed := v.Args[k]; !fixed && (spec.Type != "secret" || v.Files[k] != "") {
			byFlag[ext.VerbFlag(v, k)] = k
		}
	}
	given := map[string]string{}
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		flag, val, hasVal := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		k, ok := byFlag[flag]
		if !strings.HasPrefix(a, "--") || !ok {
			return nil, flow.Usagef("abox %s %s does not take %s. Run abox help %s", w.Word, verb, a, w.Word)
		}
		if !hasVal {
			if specs[k].Type == "boolean" {
				val = "true"
			} else if i+1 < len(rest) {
				i++
				val = rest[i]
			} else {
				return nil, flow.Usagef("--%s needs a value", flag)
			}
		}
		given[k] = val
	}
	return given, nil
}
