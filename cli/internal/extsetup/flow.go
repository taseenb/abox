// Package extsetup walks an extension's declared setup: a choice, then its steps over the extension's own ops (show a
// read's SetupShow answer, a form over an op's declared args, a hand-off in the browser), then a read. Each step is
// something `abox ext op` can do already, so the setup adds no power. It names no extension, host or op: each comes
// from the box's `abox ext ops ID --json`.
package extsetup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// View: what the box declares of an extension (`abox ext ops ID --json`): its ops, with their args, and its setup.
type View struct {
	ID    string     `json:"id"`
	Name  string     `json:"name,omitempty"` // the manifest's name: the people question's word for the source
	Ops   []Op       `json:"ops"`
	Setup *ext.Setup `json:"setup,omitempty"`
}

// Op: one of the extension's ops (Name is ID.NAME), its declared args by name, and its hand-off's origins.
type Op struct {
	Name    string               `json:"name"`
	Kind    string               `json:"kind"`
	Secrets []string             `json:"secrets"`
	Handoff []string             `json:"handoff,omitempty"`
	Specs   map[string]ext.OpArg `json:"arg_specs,omitempty"`
}

// op: the extension's op name (bare), nil when the box does not declare it.
func (v *View) op(name string) *Op {
	for i := range v.Ops {
		if v.Ops[i].Name == ext.OpName(v.ID, name) {
			return &v.Ops[i]
		}
	}
	return nil
}

// Show: a show step's read's answer (the author's SetupShow).
type Show struct {
	Lines []string `json:"lines"`
	Link  *struct {
		Label string `json:"label"`
		URL   string `json:"url"`
	} `json:"link,omitempty"`
	Wait string `json:"wait,omitempty"`
}

// Driver: where the flow asks, reads and runs. The box runs every op as root; this machine reads every file.
type Driver interface {
	// Form asks fields on a terminal.
	Form(ctx context.Context, title string, fields ...ui.Field) error
	// Wait shows line and waits for Enter.
	Wait(ctx context.Context, line string) error
	// Op runs the extension's op with its KEY=VALUE words, its output shown; secret ("" for none) is the one secret
	// argument it gets on standard input, value.
	Op(ctx context.Context, op string, words []string, secret string, value []byte) error
	// Read runs verb (`ext op ID OP`, or a core read's words) on the box and returns its JSON answer.
	Read(ctx context.Context, verb []string) ([]byte, error)
	// Print runs verb on the box, its output shown.
	Print(ctx context.Context, verb []string) error
	// ReadFile reads path on this machine (~/ the home), at most limit bytes; past it an error.
	ReadFile(path string, limit int) (string, []byte, error)
	// Browse opens the box's web UI at path in a browser on this machine, its words shown; false when it does not from
	// here (the box itself): the flow names the command.
	Browse(ctx context.Context, path string) (bool, error)
	// Hint: the command for the box as it is typed here (`abox -b my-box `, `sudo abox `); Where: the box in words.
	Hint() string
	Where() string
}

// Flow walks View's setup over D, its lines on Out and a refusal it asks again after on Err.
type Flow struct {
	View View
	D    Driver
	Out  io.Writer
	Err  io.Writer
}

// Run: the choice, its steps in order, the setup's person (person.go), then the setup's read. An extension with no
// setup is refused with the command that lists its operations.
func (f *Flow) Run(ctx context.Context) error {
	s := f.View.Setup
	if s == nil {
		return fmt.Errorf("extension %s has no guided setup. Run %sext ops %s to see its operations", f.View.ID, f.D.Hint(), f.View.ID)
	}
	c, err := f.choose(ctx, s)
	if err != nil {
		return err
	}
	for _, st := range c.Steps {
		if err := f.step(ctx, c, st); err != nil {
			return err
		}
	}
	if s.Person != "" {
		if err := f.person(ctx, s.Person); err != nil {
			return err
		}
	}
	if s.Then == "" {
		return nil
	}
	if err := f.D.Print(ctx, ReadVerb(f.View.ID, s.Then)); err != nil {
		return fmt.Errorf("could not read the box's view (%v). Run %s%s to see it", err, f.D.Hint(), strings.Join(ReadVerb(f.View.ID, s.Then), " "))
	}
	return nil
}

// ReadVerb: a declared read's command words: the extension's own op (NAME or ID.NAME) through ext op, a core read
// (NS.NAME) the command that prints it (ext.CoreReads; projects.list: project list).
func ReadVerb(id, read string) []string {
	ns, name, dotted := strings.Cut(read, ".")
	if !dotted {
		return []string{"ext", "op", id, read}
	}
	if ns == id {
		return []string{"ext", "op", id, name}
	}
	if words, ok := ext.CoreReads[read]; ok {
		return slices.Clone(words)
	}
	return []string{ns, strings.ReplaceAll(name, "_", "-")}
}

func (f *Flow) choose(ctx context.Context, s *ext.Setup) (ext.SetupChoice, error) {
	fmt.Fprintln(f.Out, render.Line(s.Title))
	if len(s.Choices) == 1 {
		return s.Choices[0], nil
	}
	labels := make([]string, len(s.Choices))
	for i, c := range s.Choices {
		labels[i] = c.Label
		if c.Detail != "" {
			fmt.Fprintf(f.Out, "  %s: %s\n", render.Line(c.Label), render.Line(c.Detail))
		}
	}
	picked := labels[0]
	if err := f.D.Form(ctx, s.Choose, ui.Field{Label: s.Choose, Radio: &picked, Options: labels}); err != nil {
		return ext.SetupChoice{}, err
	}
	return s.Choices[max(slices.Index(labels, picked), 0)], nil
}

func (f *Flow) step(ctx context.Context, c ext.SetupChoice, st ext.SetupStep) error {
	switch {
	case st.Show != "":
		return f.show(ctx, st.Show)
	case st.Handoff != "":
		return f.handoff(ctx, c, st)
	}
	return f.op(ctx, st, nil)
}

func (f *Flow) show(ctx context.Context, name string) error {
	out, err := f.D.Read(ctx, []string{"ext", "op", f.View.ID, name})
	if err != nil {
		return fmt.Errorf("could not read %s on %s (%v). Run %sext op %s %s to see it", ext.OpName(f.View.ID, name),
			f.D.Where(), err, f.D.Hint(), f.View.ID, name)
	}
	var a struct {
		Result Show `json:"result"`
	}
	if err := json.Unmarshal(out, &a); err != nil {
		return fmt.Errorf("%s's answer is not a setup's lines: %v", ext.OpName(f.View.ID, name), err)
	}
	for _, l := range a.Result.Lines {
		fmt.Fprintln(f.Out, render.Line(l))
	}
	if l := a.Result.Link; l != nil && l.URL != "" {
		fmt.Fprintf(f.Out, "  %s: %s\n", render.Line(l.Label), render.Line(l.URL))
	}
	if a.Result.Wait != "" {
		return f.D.Wait(ctx, render.Line(a.Result.Wait))
	}
	return nil
}

// op asks the step's args (the last answers the next form's defaults), checks them here, and runs the op with its one
// secret on standard input; a refusal asks again when the step retries. A secret read from a file names it to delete.
func (f *Flow) op(ctx context.Context, st ext.SetupStep, given map[string]string) error {
	o := f.View.op(st.Op)
	if o == nil {
		return fmt.Errorf("the box's extension %s has no operation %s. Run %sext ops %s to see them", f.View.ID, st.Op, f.D.Hint(), f.View.ID)
	}
	answers := map[string]*answer{}
	for k, v := range given {
		answers[k] = &answer{text: v, given: true}
	}
	for {
		a, err := f.ask(ctx, o, st, answers)
		if err != nil {
			return err
		}
		err = f.D.Op(ctx, st.Op, a.words, a.secret, a.value)
		clear(a.value)
		if err == nil {
			if a.file != "" {
				fmt.Fprintf(f.Out, "The %s reached %s on standard input only. Delete its file from this machine: rm %s\n",
					a.secret, f.D.Where(), render.ShellWord(a.file))
			}
			return nil
		}
		if !st.Retry {
			return err
		}
		fmt.Fprintf(f.Err, "abox: %v\n", err)
		again := false
		if ferr := f.D.Form(ctx, "It did not work", ui.Field{Label: "Try again", Confirm: &again}); ferr != nil || !again {
			return err
		}
	}
}

// answer: one field's text, or a run's words and its secret.
type answer struct {
	text   string
	yes    bool
	given  bool // from a flag: not asked
	words  []string
	secret string
	value  []byte
	file   string
}

// plainField asks an argument that is no secret: a yes or no, one of its values, or a text that is checked (an empty one
// is not, when optional).
func plainField(name string, spec ext.OpArg, text *string, yes *bool, optional bool) ui.Field {
	field := ui.Field{Label: name, Placeholder: spec.Description}
	switch {
	case spec.Type == "boolean":
		field.Confirm = yes
	case len(spec.Enum) > 0:
		field.Radio, field.Options = text, spec.Enum
	default:
		field.TextInput, field.Check = text, func(s string) error {
			if s = strings.TrimSpace(s); s == "" && optional {
				return nil
			}
			return Check(spec, s)
		}
	}
	return field
}

func (f *Flow) ask(ctx context.Context, o *Op, st ext.SetupStep, last map[string]*answer) (answer, error) {
	var fields []ui.Field
	var secrets []string
	for _, name := range st.Ask {
		spec := o.Specs[name]
		a := last[name]
		if a == nil {
			a = &answer{}
			last[name] = a
		}
		if a.given {
			if err := checkGiven(spec, a, st.Files[name] != ""); err != nil {
				return answer{}, err
			}
			continue
		}
		field := ui.Field{Label: name, Placeholder: spec.Description}
		switch {
		case spec.Type == "secret":
			secrets = append(secrets, name)
			if flag := st.Files[name]; flag != "" {
				field.Label, field.Placeholder = name+" (a file on this machine)", "a path on this machine"
				field.TextInput, field.Check = &a.text, func(s string) error {
					_, data, err := f.D.ReadFile(s, readLimit(spec))
					defer clear(data)
					if err != nil {
						return err
					}
					return Check(spec, strings.TrimSpace(string(data)))
				}
			} else {
				field.TextInput, field.Secret, field.Check = &a.text, true, func(s string) error { return Check(spec, strings.TrimSpace(s)) }
			}
		default:
			field = plainField(name, spec, &a.text, &a.yes, false)
		}
		fields = append(fields, field)
	}
	if len(secrets) > 1 {
		return answer{}, fmt.Errorf("the step asks %d secrets (%s), and an operation gets one on standard input", len(secrets), strings.Join(secrets, ", "))
	}
	if len(fields) > 0 {
		if err := f.D.Form(ctx, ext.OpName(f.View.ID, st.Op), fields...); err != nil {
			return answer{}, err
		}
	}
	out := answer{}
	for _, k := range slices.Sorted(maps.Keys(st.Args)) {
		out.words = append(out.words, fmt.Sprintf("%s=%v", k, st.Args[k]))
	}
	for _, name := range st.Ask {
		spec, a := o.Specs[name], last[name]
		switch {
		case spec.Type == "secret" && st.Files[name] != "":
			path, data, err := f.D.ReadFile(a.text, readLimit(spec))
			if err != nil {
				return answer{}, err
			}
			if err := Check(spec, strings.TrimSpace(string(data))); err != nil {
				clear(data)
				return answer{}, fmt.Errorf("the %s in %s: %v", name, path, err)
			}
			out.secret, out.file, out.value = name, path, data
		case spec.Type == "secret":
			out.secret, out.value = name, []byte(strings.TrimSpace(a.text))
			a.text = ""
		case spec.Type == "boolean":
			out.words = append(out.words, fmt.Sprintf("%s=%t", name, a.yes))
		default:
			out.words = append(out.words, name+"="+strings.TrimSpace(a.text))
		}
	}
	return out, nil
}

// readLimit: a secret file's bytes at most: its arg's max_len (else an op argument's) and a line's end.
func readLimit(spec ext.OpArg) int {
	if spec.MaxLen > 0 {
		return spec.MaxLen + 2
	}
	return ext.OpArgMaxLen + 2
}

// Check: an asked value against its declared arg (here, before anything runs): not empty, at most max_len, its
// pattern, a number's shape; the box checks it again. The error never holds the value.
func Check(spec ext.OpArg, s string) error {
	limit := spec.MaxLen
	if limit == 0 {
		limit = ext.OpArgMaxLen
	}
	switch {
	case s == "":
		return errors.New("it is empty")
	case len(s) > limit:
		return fmt.Errorf("it is longer than %d characters", limit)
	case spec.Type == "number" && strings.Trim(s, "0123456789.-") != "":
		return errors.New("it is a number")
	case spec.Pattern != "":
		if re, err := regexp.Compile(spec.Pattern); err != nil || !re.MatchString(s) {
			return fmt.Errorf("it does not match %s", spec.Pattern)
		}
	}
	return nil
}

// RunOp runs one op step outside a setup (a word's verb): given holds the args its flags gave (a file's path for a
// secret in st.Files); st.Ask's others are asked in a form.
func (f *Flow) RunOp(ctx context.Context, st ext.SetupStep, given map[string]string) error {
	return f.op(ctx, st, given)
}

// checkGiven: a flag's value against its declared arg, before anything runs (a file is read and checked when sent).
func checkGiven(spec ext.OpArg, a *answer, file bool) error {
	switch {
	case file:
		return nil
	case spec.Type == "boolean":
		yes, err := strconv.ParseBool(a.text)
		if err != nil {
			return flow.Usagef("%q is not true or false", a.text)
		}
		a.yes = yes
		return nil
	}
	return Check(spec, strings.TrimSpace(a.text))
}
