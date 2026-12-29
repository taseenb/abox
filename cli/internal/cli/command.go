// Package cli is the command framework: commands are data; it owns parsing, help, --json, exit codes and checks.
package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// APIVersion is the client-to-box contract (--json results and transport); bumped only on an incompatible change.
const APIVersion = 1

type Where int

const (
	Anywhere Where = iota
	OnBox
	OnClient
	// Both commands act on this machine, then on the chosen box (`abox update`).
	Both
)

func (w Where) String() string {
	switch w {
	case OnBox:
		return "box"
	case OnClient:
		return "client"
	case Both:
		return "both"
	}
	return "anywhere"
}

type Remote int

const (
	RemoteNone Remote = iota
	RemoteDecode
	RemotePassthrough
	RemoteInteractive
	RemoteLocal
)

func (r Remote) String() string {
	switch r {
	case RemoteDecode:
		return "decode"
	case RemotePassthrough:
		return "passthrough"
	case RemoteInteractive:
		return "interactive"
	case RemoteLocal:
		return "client-run"
	}
	return "none"
}

type Needs uint

const (
	NeedRoot Needs = 1 << iota
	NeedInstalled
	NeedTty
)

func (n Needs) Names() []string {
	names := []string{}
	for _, c := range []struct {
		bit  Needs
		name string
	}{{NeedRoot, "root"}, {NeedInstalled, "installed"}, {NeedTty, "tty"}} {
		if n&c.bit != 0 {
			names = append(names, c.name)
		}
	}
	return names
}

type Spec struct {
	Path []string // {"web", "enable"}: words of lower-case letters, digits and hyphens
	Args string
	// MinArgs: positional words needed by a spec whose Args holds a `|` outside brackets.
	MinArgs int
	Summary string
	Long    string
	// Examples: whole command lines (`abox …`, or `sudo abox …` on a box), help's examples.
	Examples []string
	Where    Where
	Needs    Needs
	Remote   Remote
	NoJSON   bool
	Hidden   bool
	// SudoOnBox: run with sudo on the box though not NeedRoot (which implies it).
	SudoOnBox bool

	// ClientSecrets: flags naming a client-side secret, sent on the remote command's stdin (the value becomes -).
	ClientSecrets []SecretFlag

	// TerminalOnly: why a RemoteInteractive verb cannot run from a client with no terminal (naming its non-interactive
	// form); refused before connecting, unless a ClientSecrets flag is given. "": runs without one.
	TerminalOnly string
	// TerminalOnlyWords: when set, TerminalOnly holds only for the words (the arguments without the flags) it accepts:
	// one command whose verbs differ (harness files: list runs without a terminal, new and edit need one).
	TerminalOnlyWords func(words []string) bool
	// ClientHintFlag: a flag the client sets to its own command for the box, for hints printed straight to the
	// terminal.
	ClientHintFlag string

	// CheckFlags: a usage check of the parsed flags, before the box is named or reached.
	CheckFlags func(fs *flag.FlagSet) error

	Decode  func(raw []byte) (Result, error)
	RawArgs bool

	// ClientRun: a RawArgs command's run from a client (never on the box itself): it may check this machine first and
	// send its own facts apart (a session's git identity, on standard input); send runs the command on the box.
	ClientRun func(ctx context.Context, e *Env, box string, args []string, send func(args []string) (Result, error)) (Result, error)

	// Raw takes its arguments untouched when Wants says so (the installer's box form).
	Raw *RawForm

	// AfterBox: also runs on this machine when it is not a box and none is chosen (`uninstall`).
	AfterBox bool

	// BoxForm: a RemoteLocal command that also runs on a box itself; it checks its needs itself (Env.Require).
	BoxForm bool

	// BoxOptional: a RemoteLocal command that also runs with no box (`abox update`); it checks its needs itself.
	BoxOptional bool

	// Progress: the command shows its steps (Env.Steps); run from a client without ssh -t, the client's terminal draws
	// its spinner (--client-term).
	Progress bool

	// NamesTheBox: the answer names the box and how it was chosen (Env.BoxChosen), so the note that names a box chosen
	// by default is said only when the command fails.
	NamesTheBox bool

	// ShowsBox: the command names the box it runs on (the model view's header); run from a client, the box is told the
	// client's name for it (--client-box=NAME, Env.ClientBox). No other command gets the option.
	ShowsBox bool

	// PullsConfig: the command may change the box's config.json (the model view, model set, harness default); run from a
	// client and done, the client brings that file here as config sync would, when its own copy has not changed since.
	PullsConfig bool

	// ShowsWithoutArgs: with no word but flags the command only shows (harness default), so a client does not pull
	// after it (PullsConfig).
	ShowsWithoutArgs bool
}

// HiddenFlag starts the usage of a flag no one types (what a client or abox itself passes): help and `abox commands`
// leave it out (`commands --all` shows it), and it still parses.
//
//	fs.StringVar(&r.staged, "staged", "", cli.HiddenFlag+"install the tree the box staged as `HEX`")
const HiddenFlag = "(internal) "

func flagHidden(f *flag.Flag) bool { return strings.HasPrefix(f.Usage, HiddenFlag) }

// SecretFlag: a flag of Spec.ClientSecrets. Keyed: KEY=PATH|-, else PATH|-.
type SecretFlag struct {
	Name  string
	Keyed bool
}

type RawForm struct {
	Wants func(e *Env, args []string) bool
	Run   func(ctx context.Context, e *Env, args []string) int
}

func (s Spec) Name() string {
	return strings.Join(s.Path, " ")
}

type Result interface {
	Human(w io.Writer, r *render.Renderer)
}

// Painted is a Result with colour: on a terminal with colour on, Paint writes its text with p's styles straight to the
// terminal, so it makes each of its words safe itself (render.Line); elsewhere it writes plain (p.Plain).
type Painted interface {
	Result
	Paint(w io.Writer, r *render.Renderer, p ui.Paint)
}

type Notice struct {
	Message string `json:"message"`
}

func Say(format string, args ...any) *Notice {
	return &Notice{Message: fmt.Sprintf(format, args...)}
}

func (n *Notice) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintln(w, n.Message)
}

type Command struct {
	Spec
	bind func() *invocation
}

type invocation struct {
	flags *flag.FlagSet // Spec.CheckFlags reads it
	json  *bool
	run   func(ctx context.Context, e *Env, args []string) (Result, error)
}

func Define[R any](spec Spec, declare func(fs *flag.FlagSet, req *R), run func(ctx context.Context, e *Env, req *R, args []string) (Result, error)) *Command {
	return &Command{Spec: spec, bind: func() *invocation {
		req := new(R)
		fs := flag.NewFlagSet(spec.Name(), flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		if declare != nil {
			declare(fs, req)
		}
		inv := &invocation{flags: fs}
		if !spec.NoJSON && !spec.RawArgs {
			inv.json = fs.Bool("json", false, "print JSON")
		}
		inv.run = func(ctx context.Context, e *Env, args []string) (Result, error) {
			return run(ctx, e, req, args)
		}
		return inv
	}}
}

func Simple(spec Spec, run func(ctx context.Context, e *Env, args []string) (Result, error)) *Command {
	return Define(spec, nil, func(ctx context.Context, e *Env, _ *struct{}, args []string) (Result, error) {
		return run(ctx, e, args)
	})
}

// DecodeAs returns a decoder for Spec.Decode. Unknown fields are ignored, so a client and a box a release apart agree.
func DecodeAs[T Result](raw []byte) (Result, error) {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("the box's answer is not what this client expects: %w", err)
	}
	return v, nil
}

func runsOnABox(name string) error {
	return fmt.Errorf("%q runs on a box. Run abox -b BOX %s, or set a default box with abox default NAME. abox list shows the boxes you registered", name, name)
}
