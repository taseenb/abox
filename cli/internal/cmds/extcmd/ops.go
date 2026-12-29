package extcmd

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
)

// OpsList is `abox ext ops ID`: the extension's admin operations, as its consent shows them, and its declared command
// word and setup (a client's flow reads them here: it carries no manifest).
type OpsList struct {
	ID       string        `json:"id"`
	Name     string        `json:"name,omitempty"` // the manifest's name (a setup's people question says it)
	Ops      []OpView      `json:"ops"`
	Commands *ext.Commands `json:"commands,omitempty"`
	Setup    *ext.Setup    `json:"setup,omitempty"`
	lines    []string
}

type OpView struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Summary  string   `json:"summary"`
	Args     []string `json:"args"`
	Secrets  []string `json:"secrets"`
	Seals    []string `json:"seals"`
	Sets     []string `json:"sets"`
	Handoff  []string `json:"handoff,omitempty"`
	Network  bool     `json:"network"`
	TimeoutS int      `json:"timeout_s"`
	// ArgSpecs: each arg's declaration (type, pattern, max_len, enum), secrets too, for a form that checks it here.
	ArgSpecs map[string]ext.OpArg `json:"arg_specs"`
}

func (l *OpsList) Human(w io.Writer, _ *render.Renderer) {
	if len(l.lines) == 0 {
		fmt.Fprintf(w, "extension %s has no admin operations\n", l.ID)
		return
	}
	for _, line := range l.lines {
		fmt.Fprintln(w, render.Line(line))
	}
}

func opsCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"ext", "ops"},
		Args:    "[ID]",
		Summary: "list an installed extension's admin operations",
		Long:    "abox ext op ID NAME runs one.",
		Examples: []string{
			"abox ext ops my-ext",
		},
		Where:  cli.OnBox,
		Remote: cli.RemoteInteractive,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		usage := flow.Usagef("ext ops takes one extension's id")
		if len(args) > 1 || len(args) == 1 && !ext.IsID(args[0]) {
			return nil, usage
		}
		id, err := installedWith(ctx, e, args, usage, func(m *ext.Manifest) bool { return len(m.Ops) > 0 })
		if err != nil {
			return nil, err
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		m := ops.InstalledManifest(e.FS, p, id)
		if m == nil {
			return nil, fmt.Errorf("extension %s is not installed", id)
		}
		out := &OpsList{ID: m.ID, Name: m.Name, Ops: []OpView{}, Commands: m.Commands, Setup: m.Setup, lines: m.OpLines()}
		for _, name := range m.OpNames() {
			o := m.Ops[name]
			kind := "read"
			switch {
			case o.Callback:
				kind = "callback"
			case o.Write:
				kind = "write"
			}
			v := OpView{Name: ext.OpName(m.ID, name), Kind: kind, Summary: o.Summary, Args: []string{}, Secrets: o.SecretArgs(),
				Seals: orEmpty(o.Seals), Sets: orEmpty(o.Sets), Network: o.Network, TimeoutS: o.Timeout(), ArgSpecs: o.Args}
			if v.ArgSpecs == nil {
				v.ArgSpecs = map[string]ext.OpArg{}
			}
			if v.Secrets == nil {
				v.Secrets = []string{}
			}
			for _, k := range slices.Sorted(maps.Keys(o.Args)) {
				if o.Args[k].Type != "secret" {
					v.Args = append(v.Args, k)
				}
			}
			if o.Handoff != nil {
				v.Handoff = o.Handoff.Origins
			}
			out.Ops = append(out.Ops, v)
		}
		return out, nil
	})
}

// secretFlags: --secret KEY=PATH|- (repeated): a secret argument's value from a file or standard input, never a word.
type secretFlags map[string]string

func (s secretFlags) String() string { return "" }

func (s secretFlags) Set(v string) error {
	k, src, ok := strings.Cut(v, "=")
	if !ok || k == "" || src == "" {
		return fmt.Errorf("--secret takes KEY=PATH or KEY=-")
	}
	s[k] = src
	return nil
}

type OpAnswer struct {
	Op     string `json:"op"`
	Result any    `json:"result"`
}

func (a *OpAnswer) Human(w io.Writer, _ *render.Renderer) {
	data, err := json.MarshalIndent(a.Result, "", "  ")
	if err != nil || string(data) == "null" {
		fmt.Fprintf(w, "%s: done\n", a.Op)
		return
	}
	fmt.Fprintf(w, "%s\n", data)
}

func opCommand() *cli.Command {
	type request struct{ secrets secretFlags }
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "op"},
		Args:    "ID NAME [KEY=VALUE...]",
		Summary: "run an installed extension's admin operation",
		Long:    "A secret argument comes only from --secret, never the command line.",
		Examples: []string{
			"abox ext op my-ext hello",
		},
		Where:         cli.OnBox,
		Needs:         cli.NeedRoot | cli.NeedInstalled,
		Remote:        cli.RemotePassthrough,
		ClientSecrets: []cli.SecretFlag{{Name: "secret", Keyed: true}},
	}, func(fs *flag.FlagSet, r *request) {
		r.secrets = secretFlags{}
		fs.Var(r.secrets, "secret", "a secret argument, `KEY=PATH`, or KEY=- for standard input (repeatable on the box, once from a client)")
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		if len(args) < 2 || !ext.IsID(args[0]) {
			return nil, flow.Usagef("ext op takes an extension's id, an operation's name, and its KEY=VALUE arguments")
		}
		name := ext.OpName(args[0], args[1])
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		m := ops.InstalledManifest(e.FS, p, args[0])
		if m == nil {
			return nil, fmt.Errorf("extension %s is not installed", args[0])
		}
		o, declared := m.Ops[args[1]]
		op, ok := ops.LookupIn(e.FS, p)(name)
		switch {
		case !declared || !ok:
			return nil, flow.Usagef("extension %s has no operation %s. Run abox ext ops %s to list them", args[0], args[1], args[0])
		case o.Callback:
			return nil, flow.Usagef("%s is a callback. Only the web's hand-off calls it", name)
		case o.Handoff != nil:
			return nil, flow.Usagef("%s opens a form in a browser. Run %s", name, handoffCommand(e, m, args[1]))
		}
		values, err := opValues(name, o, args[2:])
		if err != nil {
			return nil, err
		}
		for k := range r.secrets {
			if a, known := o.Args[k]; !known || a.Type != "secret" {
				return nil, flow.Usagef("%s is not one of %s's secret arguments", k, name)
			}
		}
		raw, err := json.Marshal(values)
		if err != nil {
			return nil, err
		}
		decoded, err := op.Decode(raw)
		if err != nil {
			return nil, cliError(err)
		}
		// the helper reads each secret from its file or standard input itself
		decoded.(*ops.ExtOpArgs).SecretFiles = r.secrets
		d := ops.CLIDeps(ctx, e.Session, p, e.Warnf)
		d.Env = &e.Env
		res, err := ops.Do(ctx, d, op, decoded)
		if err != nil {
			return nil, cliError(err)
		}
		return answerOf(e, name, res)
	})
}

// answerOf: a refusal (the result's error) is printed and exits 1.
func answerOf(e *cli.Env, name string, res any) (cli.Result, error) {
	answer := &OpAnswer{Op: name, Result: res}
	if ops.ResultError(res) != "" {
		return nil, cli.Failed(e, answer, 1)
	}
	return answer, nil
}

// opValues: an op's KEY=VALUE words as its arguments, typed by their declarations; a secret is never a word.
func opValues(name string, o ext.AdminOp, words []string) (map[string]any, error) {
	values := map[string]any{}
	for _, kv := range words {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return nil, flow.Usagef("%q is not KEY=VALUE", kv)
		}
		a, known := o.Args[k]
		switch {
		case !known:
			return nil, flow.Usagef("%s takes no argument %s", name, k)
		case a.Type == "secret":
			return nil, flow.Usagef("%s is a secret, so it never goes on the command line. Pass it with --secret %s=PATH or --secret %s=-", k, k, k)
		case a.Type == "number":
			n, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return nil, flow.Usagef("%s is a number", k)
			}
			values[k] = n
		case a.Type == "boolean":
			b, err := strconv.ParseBool(v)
			if err != nil {
				return nil, flow.Usagef("%s is true or false", k)
			}
			values[k] = b
		default:
			values[k] = v
		}
	}
	return values, nil
}

// handoffCommand: where a hand-off op runs from a terminal: the extension's setup when one of its steps hands off to op
// (it asks the args, then opens the web's form), else abox web on the op's form.
func handoffCommand(e *cli.Env, m *ext.Manifest, op string) string {
	if m.Setup != nil && m.SetupCommand() != "" {
		for _, c := range m.Setup.Choices {
			for _, st := range c.Steps {
				if st.Handoff == op {
					return e.Render.Hint(true, m.SetupCommand())
				}
			}
		}
	}
	return e.Render.Hint(true, "web --open "+render.ShellWord("/config/extensions?op="+ext.OpName(m.ID, op)))
}
