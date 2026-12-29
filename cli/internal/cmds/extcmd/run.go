package extcmd

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// `abox ext run DIR op|check|service NAME [KEY=VALUE...]`: an extension's entry export, run from its folder on this
// machine by the box's runner under Node's permission model (ext/localrun.go): no box, no root, no consent. An op's
// seal and set are not applied (a box does that), and a sealed value is never printed: only its name.

const runCheckTimeout = 2 * time.Minute

type runRequest struct {
	set     []string
	secrets secretFlags
}

// RunAnswer: an op's answer, as ext op prints it, with the effects a box would apply, named only.
type RunAnswer struct {
	OpAnswer
	WouldSeal []string `json:"would_seal,omitempty"`
	WouldSet  []string `json:"would_set,omitempty"`
	Handoff   bool     `json:"handoff,omitempty"`
}

func (a *RunAnswer) Human(w io.Writer, r *render.Renderer) {
	a.OpAnswer.Human(w, r)
	for _, k := range a.WouldSeal {
		fmt.Fprintf(w, "would seal %s\n", k)
	}
	for _, k := range a.WouldSet {
		fmt.Fprintf(w, "would set %s\n", k)
	}
	if a.Handoff {
		fmt.Fprintln(w, "it hands off to a browser form, which needs a box: abox -b BOX ext dev DIR")
	}
}

// CheckVerdict: a check's verdict: ok, warning or failed, with its text.
type CheckVerdict struct {
	Check   string `json:"check"`
	Verdict string `json:"verdict"`
	Text    string `json:"text,omitempty"`
}

func (v *CheckVerdict) Human(w io.Writer, _ *render.Renderer) {
	switch v.Verdict {
	case "ok":
		fmt.Fprintln(w, "ok")
	case "warning":
		fmt.Fprintln(w, "warning: "+v.Text)
	default:
		fmt.Fprintln(w, v.Text)
	}
}

// ServiceStopped: a service's local run ended (Ctrl-C, or it returned).
type ServiceStopped struct {
	Service string `json:"service"`
	Stopped bool   `json:"stopped"`
}

func (s *ServiceStopped) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "%s stopped\n", s.Service)
}

func runCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "run"},
		Args:    "DIR op|check|service NAME [KEY=VALUE...]",
		MinArgs: 3,
		Summary: "run an op, check or service on this machine",
		Long:    "Runs it from DIR under Node's permission model, with no box and no root.",
		Examples: []string{
			"abox ext run my-ext op hello name=you",
		},
		Where: cli.Anywhere,
	}, func(fs *flag.FlagSet, r *runRequest) {
		r.secrets = secretFlags{}
		fs.Func("set", "an option, `KEY=VALUE` (repeatable)", func(s string) error {
			r.set = append(r.set, s)
			return nil
		})
		fs.Var(r.secrets, "secret", "an op's secret argument from `KEY=PATH`, or KEY=- for standard input (repeatable)")
	}, func(ctx context.Context, e *cli.Env, r *runRequest, args []string) (cli.Result, error) {
		if len(args) < 3 || !slices.Contains(ext.LocalRunKinds, args[1]) {
			return nil, flow.Usagef("ext run takes an extension's folder, op, check or service, a name, and an op's KEY=VALUE arguments")
		}
		kind, name := args[1], args[2]
		if kind != ext.KindOp && (len(args) > 3 || len(r.secrets) > 0) {
			return nil, flow.Usagef("only an op takes KEY=VALUE arguments and --secret")
		}
		node := nodeOf(ctx, e)
		net, err := localNode(ctx, e, node)
		if err != nil {
			return nil, err
		}
		src := filepath.Clean(args[0])
		m, err := runnable(ctx, e, src, "run")
		if err != nil {
			return nil, err
		}
		if err := declaredExport(m, src, kind, name); err != nil {
			return nil, err
		}
		options, err := runOptions(m, r.set)
		if err != nil {
			return nil, err
		}
		var request []byte
		if kind == ext.KindOp {
			if request, err = opRequest(e, m, name, args[3:], r.secrets, options); err != nil {
				return nil, err
			}
		}
		c, done, err := localCmd(e, node, net, m, src, kind, name, options)
		if err != nil {
			return nil, err
		}
		defer done()
		switch kind {
		case ext.KindOp:
			return runOp(ctx, e, m, name, c, request)
		case ext.KindCheck:
			return runCheck(ctx, e, name, c)
		}
		return runService(ctx, e, name, c)
	})
}

// localCmd: the local run of m's kind name from its folder src: the runner in a fresh scratch folder (done removes it),
// Node's words and the environment. net: node's permission model closes the network (localNode), so a kind name that
// declares the network gets it.
func localCmd(e *cli.Env, node string, net bool, m *ext.Manifest, src, kind, name string, options map[string]any) (sys.Cmd, func(), error) {
	dir, err := realDir(e, src)
	if err != nil {
		return sys.Cmd{}, nil, err
	}
	if link, err := ext.LocalRunLink(e.FS, dir); err != nil || link != "" {
		return sys.Cmd{}, nil, cmp.Or(err, fmt.Errorf("%s in the folder is a link that leaves it, which a local run would read. "+
			"Remove the link, or copy what it points to into the folder", link))
	}
	made, err := e.FS.MkdirTemp("", "abox-run-")
	if err != nil {
		return sys.Cmd{}, nil, fmt.Errorf("ext run: no scratch folder: %w", err)
	}
	done := func() { _ = e.FS.RemoveAll(made) }
	scratch, err := realDir(e, made)
	if err == nil {
		if werr := e.FS.WriteFile(filepath.Join(scratch, ext.LocalRunnerFile), ext.LocalRunner(), 0o644); werr != nil {
			err = fmt.Errorf("ext run: %w", werr)
		}
	}
	var env []string
	if err == nil {
		env, err = ext.LocalRunEnv(m.ID, dir, scratch, kind, options)
	}
	if err != nil {
		done()
		return sys.Cmd{}, nil, err
	}
	args := ext.LocalRunArgs(dir, scratch, kind, name, m.Entry, net && ext.LocalRunNetwork(m, kind, name))
	return sys.Cmd{Name: node, Args: args, Env: env, CleanEnv: true, Unset: ext.LocalRunDropped}, done, nil
}

// localNode refuses a Node that strips no types and warns once below the box's; net: its permission model closes the
// network (Node 25 or newer), so a networked run needs --allow-net.
func localNode(ctx context.Context, e *cli.Env, node string) (net bool, err error) {
	res, err := e.Runner.Run(ctx, sys.Cmd{Name: node, Args: []string{"-p", "process.versions.node"}, CleanEnv: true, Timeout: exportsTimeout})
	switch {
	case errors.Is(err, sys.ErrNotFound):
		return false, errors.New("ext run needs Node on this machine (22.18 or newer), and there is none on PATH. Install Node, then run ext run again")
	case err != nil:
		return false, fmt.Errorf("ext run: %s: %w", node, err)
	case !res.OK():
		return false, fmt.Errorf("ext run: %s cannot say its version: %s", node, lastLine(res.Stderr))
	}
	warning, net, err := ext.LocalRunNode(string(res.Stdout))
	if err != nil {
		return false, err
	}
	if warning != "" {
		e.Warnf("%s", warning)
	}
	return net, nil
}

// runnable: src's manifest when src validates as ext validate checks it; else validate's problems, printed. verb (run,
// dev) takes a folder.
func runnable(ctx context.Context, e *cli.Env, src, verb string) (*ext.Manifest, error) {
	own := ownIDs(ctx, e)
	checked, tree, kind := validateOutside(ctx, e, src, own)
	if !checked.OK {
		return nil, printed(e, (*Validated)(checked))
	}
	if kind != "folder" {
		return nil, flow.Usagef("ext %s takes an extension's folder, not a zip. Unzip it, then run abox ext %s DIR", verb, verb)
	}
	m, problems := ext.LoadOutside(ext.FilesReader(src, tree.Files), src, own)
	if m == nil {
		return nil, errors.New(strings.Join(problems, "; "))
	}
	return m, nil
}

// declaredExport: nil when m declares kind name with no command (the entry's export).
func declaredExport(m *ext.Manifest, src, kind, name string) error {
	var declared, command bool
	switch kind {
	case ext.KindOp:
		o, ok := m.Ops[name]
		declared, command = ok, ok && o.Run != nil
	case ext.KindService:
		s, ok := m.Services[name]
		declared, command = ok, ok && s.Run != nil
	case ext.KindCheck:
		for _, c := range m.Checks {
			if c.Name == name {
				declared, command = true, c.Command != nil
			}
		}
	}
	switch {
	case command:
		return fmt.Errorf("%s runs a command, which runs on a box. Try it there with abox -b BOX ext dev %s", name, render.ShellWord(src))
	case !declared:
		names := m.EntryExports()[kind]
		if len(names) == 0 {
			return flow.Usagef("extension %s declares no %s that runs here", m.ID, kind)
		}
		return flow.Usagef("extension %s declares no %s %s. Its %ss that run here: %s", m.ID, kind, name, kind, strings.Join(names, ", "))
	}
	return nil
}

// runOptions: the manifest's defaults with each --set KEY=VALUE, typed as ext set types them.
func runOptions(m *ext.Manifest, set []string) (map[string]any, error) {
	given := box.NewObject()
	for _, kv := range set {
		key, value, ok := strings.Cut(kv, "=")
		if !ok || key == "" {
			return nil, flow.Usagef("--set takes KEY=VALUE, not %q", kv)
		}
		if err := ext.SetOption(m, given, key, value); err != nil {
			return nil, flow.Usagef("--set %s: %v", key, err)
		}
	}
	options, problems := ext.Resolve(m.Options, plain(given), m.ID)
	if len(problems) > 0 {
		return nil, flow.Usagef("%s", strings.Join(problems, "; "))
	}
	return options, nil
}

// opRequest: the op's request ({op, args, options, box}) for its stdin, its secret arguments read here.
func opRequest(e *cli.Env, m *ext.Manifest, name string, words []string, secrets secretFlags, options map[string]any) ([]byte, error) {
	o := m.Ops[name]
	full := ext.OpName(m.ID, name)
	values, err := opValues(full, o, words)
	if err != nil {
		return nil, err
	}
	for _, k := range slices.Sorted(maps.Keys(secrets)) {
		if a, known := o.Args[k]; !known || a.Type != "secret" {
			return nil, flow.Usagef("%s is not one of %s's secret arguments", k, full)
		}
		var data []byte
		if src := secrets[k]; src == "-" {
			data, err = io.ReadAll(io.LimitReader(e.In, ext.OpArgMaxLen+2))
		} else {
			data, err = e.FS.ReadFileLimit(src, ext.OpArgMaxLen+2)
		}
		if err != nil {
			return nil, flow.Usagef("--secret %s: %s cannot be read", k, secrets[k])
		}
		values[k] = strings.TrimRight(string(data), "\r\n")
	}
	// as the box checks them (its max_len, enum, pattern), not by type only
	if err := ext.DecodeOpArgs(o, values); err != nil {
		return nil, flow.Usagef("%s's arguments do not fit: %v", full, err)
	}
	return json.Marshal(map[string]any{"op": name, "args": values, "options": options, "box": map[string]any{}})
}

// realDir: path made absolute with its links resolved, as Node's permission model compares paths.
func realDir(e *cli.Env, path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("ext run: %w", err)
	}
	real, err := e.FS.Resolve(abs)
	if err != nil {
		return "", fmt.Errorf("ext run: %w", err)
	}
	return real, nil
}

// runOp: the request on stdin, the entry's logs to stderr; the answer printed as ext op prints it.
func runOp(ctx context.Context, e *cli.Env, m *ext.Manifest, name string, c sys.Cmd, request []byte) (cli.Result, error) {
	out, err := localOp(ctx, e, m, name, c, request)
	if err != nil {
		return nil, err
	}
	if ops.ResultError(out.Result) != "" {
		return nil, cli.Failed(e, out, 1)
	}
	return out, nil
}

// localOp: op name's answer from its local run c, the request on stdin and the entry's logs to stderr; its {error}
// (or no JSON) is the error.
func localOp(ctx context.Context, e *cli.Env, m *ext.Manifest, name string, c sys.Cmd, request []byte) (*RunAnswer, error) {
	full := ext.OpName(m.ID, name)
	c.Stdin, c.Stderr, c.Timeout = bytes.NewReader(request), e.Err, time.Duration(m.Ops[name].Timeout())*time.Second
	res, err := e.Runner.Run(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("ext run: %s: %w", full, err)
	}
	var answer struct {
		Result  json.RawMessage            `json:"result"`
		Seal    map[string]json.RawMessage `json:"seal"`
		Set     map[string]json.RawMessage `json:"set"`
		Handoff json.RawMessage            `json:"handoff"`
		Error   *string                    `json:"error"`
	}
	line := lastLine(res.Stdout)
	if json.Unmarshal([]byte(line), &answer) != nil {
		if !res.OK() {
			return nil, fmt.Errorf("%s fails: it exits with code %d", full, res.ExitCode)
		}
		return nil, fmt.Errorf("%s answered no JSON: %s", full, line)
	}
	if answer.Error != nil {
		return nil, fmt.Errorf("%s fails: %s", full, denied(*answer.Error))
	}
	var result any
	if len(answer.Result) > 0 {
		_ = json.Unmarshal(answer.Result, &result)
	}
	out := &RunAnswer{OpAnswer: OpAnswer{Op: full, Result: result}, Handoff: len(answer.Handoff) > 0 && string(answer.Handoff) != "null"}
	for k := range answer.Seal {
		out.WouldSeal = append(out.WouldSeal, k)
	}
	for k := range answer.Set {
		out.WouldSet = append(out.WouldSet, k)
	}
	slices.Sort(out.WouldSeal)
	slices.Sort(out.WouldSet)
	return out, nil
}

// runCheck: the runner's exit is the verdict: 0 ok, ext.CheckWarnExit a warning, else a failure; its text on stderr.
func runCheck(ctx context.Context, e *cli.Env, name string, c sys.Cmd) (cli.Result, error) {
	c.Timeout = runCheckTimeout
	res, err := e.Runner.Run(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("ext run: check %s: %w", name, err)
	}
	lines := slices.DeleteFunc(strings.Split(string(res.Stderr), "\n"), func(s string) bool { return strings.TrimSpace(s) == "" })
	text := ""
	if len(lines) > 0 {
		text, lines = lines[len(lines)-1], lines[:len(lines)-1]
	}
	if res.OK() {
		lines = append(lines, text) // a passing check's lines are all its log
	}
	for _, l := range lines {
		fmt.Fprintln(e.Err, l)
	}
	switch {
	case res.OK():
		return &CheckVerdict{Check: name, Verdict: "ok"}, nil
	case res.ExitCode == ext.CheckWarnExit:
		return &CheckVerdict{Check: name, Verdict: "warning", Text: text}, nil
	}
	if text == "" {
		text = fmt.Sprintf("the check exits with code %d", res.ExitCode)
	}
	return nil, cli.Failed(e, &CheckVerdict{Check: name, Verdict: "failed", Text: denied(text)}, 1)
}

// runService: the service until Ctrl-C, in its own process group (the terminal's interrupt reaches abox only, which
// stops Node with SIGTERM, so the service's signal aborts); its output streamed.
func runService(ctx context.Context, e *cli.Env, name string, c sys.Cmd) (cli.Result, error) {
	c.Stdout, c.Stderr, c.NewProcessGroup = e.Out, e.Err, true
	res, err := e.Runner.Run(ctx, c)
	switch {
	case ctx.Err() != nil:
		return &ServiceStopped{Service: name, Stopped: true}, nil
	case err != nil:
		return nil, fmt.Errorf("ext run: service %s: %w", name, err)
	case !res.OK():
		return nil, fmt.Errorf("service %s stops with code %d", name, res.ExitCode)
	}
	return &ServiceStopped{Service: name, Stopped: true}, nil
}

// denied: Node's refusal of a path outside the permission model, with what a local run may touch and where to try the
// rest.
func denied(text string) string {
	if !strings.Contains(text, "Access to this API has been restricted") {
		return text
	}
	return text + "\nA local run reads only the extension's folder and writes only its scratch folder (TMPDIR). " +
		"Try the rest on a box with abox -b BOX ext dev DIR"
}
