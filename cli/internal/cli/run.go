package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// Run executes one invocation (no program name) and returns 0 done, 1 failed, 2 used wrongly. --json also escapes DEL
// and C1 (render.EscapeJSON): box or file text can reach a terminal. No bare box name: a later command could take its
// place.
func Run(ctx context.Context, reg *Registry, args []string, env *Env) int {
	e := *env
	e.Registry = reg
	safeOut, safeErr := render.NewSafeWriter(env.Out), render.NewSafeWriter(env.Err)
	defer func() { _ = safeOut.Flush(); _ = safeErr.Flush() }()
	e.Out, e.Err = safeOut, safeErr
	e.TermOut, e.TermErr = env.Out, env.Err
	e.Render = render.New(render.ColorEnabled(env.Getenv, env.OutTTY), env.Now)
	e.Render.Terminal = env.OutTTY
	if env.OutTTY && env.Width != nil {
		e.Render.Width = env.Width()
	}
	if e.details == nil {
		e.details = &held{}
	}
	return run(ctx, reg, args, &e, env)
}

func run(ctx context.Context, reg *Registry, args []string, e *Env, raw *Env) int {
	box, args, err := leadingGlobals(e, args)
	if err != nil {
		return report(e, nil, err)
	}
	defer e.boxHints(raw.OutTTY, raw.ErrTTY)()
	if len(args) == 0 {
		if box == "" {
			writeTopHelp(e.Out, reg)
			return 0
		}
		return report(e, nil, flow.Usagef("--box %s needs a command. Run abox help to list them", box))
	}
	switch args[0] {
	case "-h", "--help":
		writeTopHelp(e.Out, reg)
		return 0
	case "help":
		if code, ok := extWord(ctx, reg, e, box, args[1:], true); ok {
			return code
		}
		return runHelp(reg, args[1:], e)
	case "--version":
		args = []string{"version"}
	}

	words := leadingWords(args)
	cmd, used := reg.lookup(words)
	if cmd == nil {
		if code, ok := groupHelp(reg, words, args[len(words):], e); ok {
			return code
		}
		if box == "" && len(words) > 0 && e.KnownBox != nil {
			if known, err := e.KnownBox(words[0]); err == nil && known {
				return report(e, nil, bareBoxHint(words[0]))
			}
		}
		if code, ok := aliasHelp(reg, words, args, e); ok {
			return code
		}
		// an unknown first word: a harness's alias, which the box resolves
		if alias, ok := aliasForm(reg, words, args); ok {
			if !e.aliasHasABox(box) {
				return report(e, nil, flow.Usagef("%s needs a box. Run abox -b BOX %s, or set ABOX_BOX, or run abox default NAME to set a default box", args[0], args[0]))
			}
			e.aliasTyped = aliasTyped(args, alias)
			args, words = alias, leadingWords(alias)
			cmd, used = reg.lookup(words)
		} else if err := aliasRefusal(reg, words, args); err != nil {
			return report(e, nil, err)
		}
		if cmd == nil {
			if code, ok := extWord(ctx, reg, e, box, args, false); ok {
				return code
			}
			return reportUnknown(reg, words, args, e)
		}
	}
	source := ""
	onBox := e.OnABox()
	if box == "" && (cmd.Where == OnBox || cmd.Where == Both) {
		if onBox {
			// On a box the box is this machine: ABOX_BOX is a laptop's convenience, and ssh would forward it on.
			e.noteIgnoredDefault(cmd)
		} else {
			box, source = e.boxDefault() // a default for box verbs only: `abox version` stays this machine's
		}
	}
	if box == "" && cmd.Raw != nil && cmd.Raw.Wants(e, args[used:]) {
		return cmd.Raw.Run(ctx, e, args[used:])
	}
	if box != "" {
		if err := e.checkBox(box, source); err != nil {
			return report(e, cmd, err)
		}
		e.BoxChosen = source
		switch source { // a project file or the registry chose the target: never let that be invisible
		case sourceDotEnv:
			e.boxNote = fmt.Sprintf("abox: box %s (%s)\n", box, source)
		case sourceDefault:
			e.boxNote = fmt.Sprintf("abox: box %s (default)\n", box)
		}
		if cmd.Where == OnClient {
			return report(e, cmd, flow.Usagef("%s runs on this machine, so it does not take a box", cmd.Name()))
		}
		e.Render.Box = box
		if e.DefaultBox != nil { // the relayed hints' rule (render.ClientHint): the registry's default is `abox VERB`
			def, _ := e.DefaultBox()
			e.Render.BoxIsDefault = def == box
		}
		if cmd.Remote == RemoteLocal {
			e.BoxName = box
			return runLocal(ctx, e, raw, cmd, args[used:], false)
		}
		return runRemote(ctx, e, raw, cmd, box, args[used:])
	}
	if cmd.Remote == RemoteLocal && !(cmd.BoxForm && onBox) && !cmd.BoxOptional {
		if asksHelp(cmd, args[used:]) {
			writeCommandHelp(e.Out, cmd, cmd.bind().flags, reg.visibleKids(cmd.Path))
			return 0
		}
		return report(e, cmd, NeedsABox(cmd.Name()))
	}
	// a box verb with no box chosen acts on this machine, which must then be a box
	return runLocal(ctx, e, raw, cmd, args[used:], cmd.Where == OnBox && !onBox && !cmd.AfterBox && !cmd.BoxOptional)
}

// leadingGlobals takes the options before the command's words: -b BOX (--box), -v (--verbose), and a client's, never
// typed: --client-term (its standard error is a terminal) and --client-box=NAME (its name for this box).
func leadingGlobals(e *Env, args []string) (box string, rest []string, err error) {
	for len(args) > 0 {
		switch a := args[0]; {
		case a == "--box" || a == "-b":
			if len(args) < 2 {
				return "", nil, flow.Usagef("%s needs a box name", a)
			}
			box, args = args[1], args[2:]
		case strings.HasPrefix(a, "--box="):
			box, args = strings.TrimPrefix(a, "--box="), args[1:]
		case a == "-v" || a == "--verbose":
			e.Verbose, args = true, args[1:]
		case a == clientTermFlag:
			e.ClientTerm, args = true, args[1:]
		case strings.HasPrefix(a, clientBoxFlag+"="):
			e.ClientBox, args = plainName(strings.TrimPrefix(a, clientBoxFlag+"=")), args[1:]
		default:
			return box, args, nil
		}
	}
	return box, args, nil
}

// clientTermFlag: what a client puts before the command's words when its standard error is a terminal.
const clientTermFlag = "--client-term"

// clientBoxFlag: what a client puts before a Spec.ShowsBox command's words, =NAME its name for the box.
const clientBoxFlag = "--client-box"

// plainName: a name a client sent, as a line may show it: none when it holds a control, format or space character (an
// escape, a direction mark), else cut to 64 characters.
func plainName(s string) string {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) || r == utf8.RuneError {
			return ""
		}
	}
	if r := []rune(s); len(r) > 64 {
		return string(r[:64])
	}
	return s
}

// Globals are the options a client puts before the command's words on the box: -v, --client-term when term, and
// --client-box=BOX when box is not "" (a Spec.ShowsBox command's).
func (e *Env) Globals(term bool, box string) []string {
	var out []string
	if e.Verbose {
		out = append(out, "-v")
	}
	if term {
		out = append(out, clientTermFlag)
	}
	if box != "" {
		out = append(out, clientBoxFlag+"="+box)
	}
	return out
}

// runLocal: notABox is said once the arguments parse (so help still shows).
// NeedsABox is the refusal of a client's box verb with no box.
func NeedsABox(verb string) error {
	return flow.Usagef("%s needs a box. Run abox -b BOX %s, or set ABOX_BOX, or run abox default NAME to set a default box", verb, verb)
}

func runLocal(ctx context.Context, e *Env, rawEnv *Env, cmd *Command, rest []string, notABox bool) int {
	inv := cmd.bind()
	positional, code, done := parseFor(e, cmd, inv, rest)
	if done {
		return code
	}
	if err := checkFlags(cmd, inv); err != nil {
		return report(e, cmd, err)
	}
	if notABox {
		return report(e, cmd, runsOnABox(cmd.Name()))
	}
	if !cmd.NamesTheBox {
		e.SayBoxNote()
	}
	if err := e.checkNeeds(cmd); err != nil {
		return report(e, cmd, err)
	}
	res, err := inv.run(ctx, e, positional)
	return finish(e, rawEnv, cmd, res, err)
}

func runRemote(ctx context.Context, e *Env, rawEnv *Env, cmd *Command, box string, rest []string) int {
	if e.Remote == nil {
		return report(e, cmd, errors.New("this build cannot reach a box"))
	}
	if !cmd.RawArgs {
		inv := cmd.bind()
		positional, code, done := parseFor(e, cmd, inv, rest)
		if done {
			return code
		}
		if err := checkArgCount(cmd, positional); err != nil { // here, not after an ssh round trip and a sudo prompt
			return report(e, cmd, err)
		}
		if err := checkFlags(cmd, inv); err != nil {
			return report(e, cmd, err)
		}
	}
	if len(cmd.ClientSecrets) == 0 && !cmd.NamesTheBox { // a client secret is read first: its refusal is this machine's (Env.Remote says it)
		e.SayBoxNote()
	}
	if cmd.ClientHintFlag != "" {
		rest = append(slices.Clone(rest), "--"+cmd.ClientHintFlag+"="+e.BoxHint(box))
	}
	var res Result
	var err error
	if cmd.ClientRun != nil {
		res, err = cmd.ClientRun(ctx, e, box, slices.Clone(rest), func(args []string) (Result, error) { return e.Remote(ctx, e, box, cmd, args) })
	} else {
		res, err = e.Remote(ctx, e, box, cmd, rest)
	}
	if cmd.Remote != RemoteDecode {
		e.JSON = false
	}
	return finish(e, rawEnv, cmd, res, err)
}

func parseFor(e *Env, cmd *Command, inv *invocation, rest []string) (positional []string, code int, done bool) {
	if cmd.RawArgs {
		e.JSON = false
		return rest, 0, false
	}
	positional, verbose, err := flow.ParseArgs(inv.flags, rest)
	e.Verbose = e.Verbose || verbose
	if e.Render != nil {
		e.Render.Verbose = e.Verbose
	}
	if errors.Is(err, flag.ErrHelp) {
		var kids []*Command
		if e.Registry != nil {
			kids = e.Registry.visibleKids(cmd.Path)
		}
		writeCommandHelp(e.Out, cmd, inv.flags, kids)
		return nil, 0, true
	}
	if err != nil {
		return nil, report(e, cmd, err), true
	}
	if cmd.Args == "" && len(positional) > 0 {
		return nil, report(e, cmd, flow.Usagef("%s takes no arguments, got %q", cmd.Name(), positional[0])), true
	}
	e.JSON = inv.json != nil && *inv.json
	return positional, 0, false
}

func finish(e *Env, rawEnv *Env, cmd *Command, res Result, err error) int {
	if err != nil {
		if cmd != nil && cmd.NamesTheBox {
			e.SayBoxNote() // the answer that names the box did not come
		}
		return report(e, cmd, err)
	}
	switch {
	case e.JSON:
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		var value any = struct{}{}
		if res != nil {
			value = res
		}
		if err := enc.Encode(value); err != nil {
			return report(e, cmd, fmt.Errorf("could not encode the result as JSON: %w", err))
		}
		if _, err := rawEnv.Out.Write(render.EscapeJSON(buf.Bytes())); err != nil {
			return report(e, cmd, fmt.Errorf("could not write the JSON result: %w", err))
		}
	case res != nil:
		// one write: `abox X | grep -q Y` under pipefail must not see a second write's broken pipe
		var buf bytes.Buffer
		out := e.Out
		if painted, ok := res.(Painted); ok {
			var p ui.Paint
			out, p = e.PaintOut() // a coloured terminal's: its words made safe by the result, its colours ours
			painted.Paint(&buf, e.Render, p)
		} else {
			res.Human(&buf, e.Render)
		}
		_, _ = out.Write(buf.Bytes())
	}
	if f, ok := res.(ExitCoder); ok {
		return f.ExitCode()
	}
	return 0
}

// ExitCoder is a Result whose command fails after it is shown (abox push with a refused member): its code, else 0.
type ExitCoder interface {
	ExitCode() int
}

// runHelp: `abox help` the root page, `help all` every command, `help WORDS` a command's or a group's help.
func runHelp(reg *Registry, words []string, e *Env) int {
	words = slices.DeleteFunc(slices.Clone(words), isHelpFlag)
	switch {
	case len(words) == 0:
		writeTopHelp(e.Out, reg)
		return 0
	case len(words) == 1 && words[0] == "all":
		writeAllHelp(e.Out, reg)
		return 0
	}
	if cmd, used := reg.lookup(words); cmd != nil && used == len(words) {
		writeCommandHelp(e.Out, cmd, cmd.bind().flags, reg.visibleKids(words))
		return 0
	}
	if code, ok := groupHelp(reg, words, nil, e); ok {
		return code
	}
	if code, ok := aliasHelp(reg, words, append(slices.Clone(words), "-h"), e); ok {
		return code
	}
	return report(e, nil, flow.Usagef("no such command: %s", strings.Join(words, " ")))
}

// groupHelp: a group's words alone or with -h or --help print its help; with another option they are a usage error
// that names it. Not a group (none of its commands visible): not handled.
func groupHelp(reg *Registry, words, rest []string, e *Env) (int, bool) {
	kids := reg.visibleKids(words)
	if len(words) == 0 || len(kids) == 0 {
		return 0, false
	}
	name := strings.Join(words, " ")
	if len(rest) > 0 && !slices.ContainsFunc(rest, isHelpFlag) {
		fmt.Fprintf(e.Err, "abox: %s needs a command\ntry: abox help %s\n", name, name)
		return 2, true
	}
	writeGroupHelp(e.Out, words, reg.help.Groups[name].About, kids)
	return 0, true
}

func isHelpFlag(arg string) bool { return arg == "-h" || arg == "--help" }

// asksHelp: rest, parsed as cmd's, asks for its help (a forwarded verb's words are the box's).
func asksHelp(cmd *Command, rest []string) bool {
	if cmd.RawArgs {
		return false
	}
	_, _, err := flow.ParseArgs(cmd.bind().flags, rest)
	return errors.Is(err, flag.ErrHelp)
}

// reportUnknown: an unknown word under a group names the group's help; any other, the root's.
func reportUnknown(reg *Registry, words, args []string, e *Env) int {
	if len(words) == 0 {
		return report(e, nil, flow.Usagef("unknown option: %s", args[0]))
	}
	for n := len(words) - 1; n >= 1; n-- {
		if len(reg.visibleKids(words[:n])) > 0 {
			fmt.Fprintf(e.Err, "abox: unknown command: %s\ntry: abox help %s\n", strings.Join(words[:n+1], " "), strings.Join(words[:n], " "))
			return 2
		}
	}
	return report(e, nil, flow.Usagef("unknown command: %s", strings.Join(words, " ")))
}

func report(e *Env, cmd *Command, err error) int {
	var exit *flow.ExitError
	var usage *flow.UsageError
	switch {
	case errors.As(err, &exit):
		if msg := exit.Error(); msg != "" {
			fmt.Fprintf(e.Err, "abox: %s\n", msg)
		}
		e.ShowDetails()
		return exit.Code
	case errors.As(err, &usage):
		fmt.Fprintf(e.Err, "abox: %s\n", usage.Msg)
		if cmd != nil {
			fmt.Fprintf(e.Err, "usage: %s\n", usageLine(cmd))
		} else {
			fmt.Fprintln(e.Err, "try: abox help")
		}
		return 2
	default:
		fmt.Fprintf(e.Err, "abox: %s\n", err)
		e.ShowDetails()
		return 1
	}
}

// Replace hands the process to another program; it returns only when the program could not start.
func (e *Env) Replace(program string, args []string) error { return e.ReplaceEnv(program, args, nil) }

func (e *Env) ReplaceEnv(program string, args, env []string) error {
	if e.Exec == nil {
		return errors.New("this build cannot hand the process to another program")
	}
	for _, w := range []any{e.Out, e.Err} {
		if f, ok := w.(interface{ Flush() error }); ok {
			_ = f.Flush()
		}
	}
	return e.Exec.ExecEnv(program, args, env)
}

func checkFlags(cmd *Command, inv *invocation) error {
	if cmd.CheckFlags == nil {
		return nil
	}
	return cmd.CheckFlags(inv.flags)
}

// SayBoxNote prints, once, the note that names a box chosen by default or by a project file.
func (e *Env) SayBoxNote() {
	if e.boxNote != "" {
		fmt.Fprint(e.Err, e.boxNote)
		e.boxNote = ""
	}
}

func (e *Env) noteIgnoredDefault(cmd *Command) {
	if !e.ErrTTY {
		return
	}
	if name, source := e.boxFromABOXBOX(); name != "" {
		fmt.Fprintf(e.Err, "abox: %s names box %s, but on a box that setting is ignored and %s runs here. To run it on another box, use abox -b %s %s\n", source, name, cmd.Name(), name, cmd.Name())
	}
}

func WriteJSON(w io.Writer, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("could not encode the result as JSON: %w", err)
	}
	_, err := w.Write(render.EscapeJSON(buf.Bytes()))
	return err
}

// Failed writes res as the answer (JSON under --json), then exits code.
func Failed(e *Env, res Result, code int) error {
	if e.JSON {
		if err := WriteJSON(e.Out, res); err != nil {
			return err
		}
	} else {
		var buf bytes.Buffer
		res.Human(&buf, e.Render)
		_, _ = e.Out.Write(buf.Bytes())
	}
	return flow.Exit(code)
}
