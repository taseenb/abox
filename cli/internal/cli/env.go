package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/testhooks"

	"golang.org/x/term"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

// Env is everything a command may touch of its world, never os directly, so a test builds an Env and nothing else.
type Env struct {
	flow.Env

	// Installed reports why this machine is not an installed box; nil func: cannot tell (NeedInstalled fails).
	Installed func() error
	// BoxHere answers OnABox when set (a test's machine, whatever the host is); nil: the box's files say.
	BoxHere func() bool

	KnownBox func(name string) (bool, error)

	// Word runs an installed extension's declared word (`abox WORD [VERB] [FLAGS]`, its help when help) on box ("":
	// this box), from the box's own answer; nil: no word is an extension's (the usual unknown command).
	Word func(ctx context.Context, e *Env, box string, args []string, help bool) error

	// boxNote: which box a default chose, said once the arguments parse (not on --help).
	boxNote string
	// aliasTyped: the alias words the person typed (abox WORD) when the alias resolved to a hidden command.
	aliasTyped string
	// BoxChosen: how the box was chosen when no -b named it (ABOX_BOX in the environment or ./.env, the default box).
	BoxChosen  string
	BoxNames   func() ([]string, error)
	DefaultBox func() (string, error)
	// Remote runs the command on the named box over SSH: its Result, or nil and an ExitError for the box's exit code.
	Remote func(ctx context.Context, e *Env, box string, c *Command, args []string) (Result, error)

	JSON     bool
	Render   *render.Renderer
	Registry *Registry

	// Verbose (-v, --verbose): a converted command prints its details (files, checks, restarts) as they happen.
	Verbose bool
	// ClientTerm (--client-term, which a client adds): the client's standard error is a terminal, so the command's
	// spinner is relayed there (ui.Decode) instead of drawn here.
	ClientTerm bool
	// ClientBox (--client-box=NAME, which a client adds for a command that shows the box: Spec.ShowsBox): the client's
	// name for this box, a plain name ("" when none came, or it was not plain).
	ClientBox string
	// Width is the terminal's width in columns (nil or 0: unbounded).
	Width func() int
	// details: the long lines held without -v (Details), shared by the Env's copies
	details *held
	// quiet: the command shows its steps (Quiet); a box's spinner is then not relayed over its own (ToBox)
	quiet bool
	// lines: TermOut as a coloured line is written to it (Steps', a Painted result's): through the client's hint form
	// on a box run over ssh -t (boxHints); nil: TermOut
	lines io.Writer
}

// held is the details kept in memory.
type held struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (h *held) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.buf.Write(p)
}

func (h *held) take() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := bytes.Clone(h.buf.Bytes())
	h.buf.Reset()
	return out
}

// Details is where a converted command writes its long lines: the output with -v (standard error under --json); else
// they are held, and printed under "Details:" after the error when the command fails (ShowDetails for a failure that is
// not an error).
func (e *Env) Details() io.Writer {
	if e.Verbose {
		if e.JSON {
			return e.Err
		}
		return e.Out
	}
	if e.details == nil {
		e.details = &held{}
	}
	return e.details
}

// ShowDetails prints the held details under "Details:" on standard error, once; nothing with -v (they were shown).
func (e *Env) ShowDetails() {
	if e.Verbose || e.details == nil {
		return
	}
	text := e.details.take()
	if len(bytes.TrimSpace(text)) == 0 {
		return
	}
	if text[len(text)-1] != '\n' {
		text = append(text, '\n')
	}
	fmt.Fprintln(e.Err, "Details:")
	_, _ = e.Err.Write(text)
}

// DropDetails forgets the held details: the command said what of them matters to its failure itself (a failed upgrade:
// its failed step's last lines and its log), so none are printed under "Details:" after it.
func (e *Env) DropDetails() {
	if e.details != nil {
		e.details.take()
	}
}

// Steps is the command's progress: a spinner on a terminal's standard error (relayed to the client's under
// ClientTerm), the finished lines on standard output (none under --json). Close it when done.
func (e *Env) Steps() *ui.Steps {
	o := ui.StepsOptions{Now: e.Now}
	if !e.JSON {
		o.Out, o.Paint = e.Out, ui.Paint{Plain: true}
		// a coloured line is written whole to the terminal: its words are made safe (ui.Steps), its marks are ours
		if p := ui.PaintFor(e.Getenv, e.OutTTY); !p.Plain && e.TermOut != nil {
			o.Out, o.Paint = e.lineTerm(), p
		}
	}
	switch {
	case e.ClientTerm && e.TermErr != nil:
		o.Relay = e.TermErr
	case e.ErrTTY && !e.JSON && e.TermErr != nil:
		o.Term, o.TermPaint, o.Width, o.Tick = e.TermErr, ui.PaintFor(e.Getenv, true), e.Width, ui.NewTicker
	}
	return ui.NewSteps(o)
}

// Progress is s as a flow's progress (flow.Env.Progress).
func Progress(s *ui.Steps) flow.Progress { return progress{s} }

type progress struct{ s *ui.Steps }

// Start: an end with no words is a wait (no line stays).
func (p progress) Start(words string) func(bool, string) {
	st := p.s.Start(words)
	return func(ok bool, said string) {
		switch {
		case said == "":
			st.Stop()
		case ok:
			st.Done(said)
		default:
			st.Fail(said)
		}
	}
}

func (p progress) Say(words string)  { p.s.Say(ui.OK, words) }
func (p progress) Warn(words string) { p.s.Say(ui.Warn, words) }

func OSEnv() *Env {
	return &Env{Env: flow.Env{
		Session: sys.Session{
			In:       os.Stdin,
			Out:      os.Stdout,
			Err:      os.Stderr,
			TermOut:  os.Stdout,
			TermErr:  os.Stderr,
			Getenv:   os.Getenv,
			Now:      time.Now,
			FS:       sys.OSFS{NoSync: testhooks.Test(os.Getenv)}, // a test run's world is thrown away
			Runner:   sys.OSRunner{},
			Prompt:   sys.PrompterFromEnv(os.Getenv, os.Stderr, sys.OSFS{}),
			Net:      sys.OSNet{},
			HTTP:     sys.NewHTTP(os.Getenv),
			Releases: sys.OSReleases{},
			Exec:     sys.OSExecer{},
			PeerUnit: sys.OSPeerUnit,
		},
		IsRoot: func() bool { return os.Geteuid() == 0 },
		Executable: func() (string, error) {
			path, err := os.Executable()
			if err != nil {
				return "", err
			}
			return sys.OSFS{}.Resolve(path)
		},
		InTTY:  term.IsTerminal(int(os.Stdin.Fd())),
		OutTTY: term.IsTerminal(int(os.Stdout.Fd())),
		ErrTTY: term.IsTerminal(int(os.Stderr.Fd())),
	}, Width: osWidth}
}

// osWidth: the terminal's columns, standard output's or standard error's; 0 when neither is one.
func osWidth() int {
	for _, f := range []*os.File{os.Stdout, os.Stderr} {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 0 {
			return w
		}
	}
	return 0
}

func (e *Env) Require(n Needs, name string) error {
	return e.checkNeeds(&Command{Spec: Spec{Path: strings.Fields(name), Needs: n}})
}

func (e *Env) checkNeeds(c *Command) error {
	if c.Needs&NeedRoot != 0 {
		root := e.IsRoot != nil && e.IsRoot()
		if !root && !testhooks.Test(e.Getenv) {
			name := c.Name()
			if e.aliasTyped != "" {
				name = e.aliasTyped
			}
			return fmt.Errorf("this needs root. Run it with sudo abox %s", name)
		}
	}
	if c.Needs&NeedInstalled != 0 {
		installed := e.Installed
		if installed == nil {
			installed = e.installedBox
		}
		if err := installed(); err != nil {
			return err
		}
	}
	if c.Needs&NeedTty != 0 && !e.InTTY {
		return fmt.Errorf("this command needs a terminal, but standard input is not one")
	}
	return nil
}

// BoxNamed: the person named the box, by -b or ABOX_BOX; false: it is the default box, or none.
func (e *Env) BoxNamed() bool { return e.BoxName != "" && e.BoxChosen != sourceDefault }

// OnABox: the instance manifest or the installed binary is a file (an install stopped early is a box to repair).
func (e *Env) OnABox() bool {
	if e.BoxHere != nil {
		return e.BoxHere()
	}
	if e.FS == nil || e.Getenv == nil {
		return false
	}
	p, err := box.PathsFromEnv(e.Getenv, nil)
	if err != nil {
		return false
	}
	for _, path := range []string{p.Instance, filepath.Join(p.Bin, "abox")} {
		if info, err := e.FS.Stat(path); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

func (e *Env) installedBox() error {
	p, err := box.PathsFromEnv(e.Getenv, nil)
	if err != nil {
		return err
	}
	if e.FS != nil {
		if data, err := e.FS.ReadFile(p.Instance); err == nil {
			in, err := box.ReadInstance(data)
			if err != nil {
				return fmt.Errorf("%s is not a valid %s manifest: %v", p.Instance, box.InstanceSchema, err)
			}
			if in.Valid() {
				return nil
			}
		}
	}
	return fmt.Errorf("abox is not installed (no valid %s)", p.Instance)
}

// BoxHint: `abox ` for the default box, `abox -b BOX ` otherwise.
func (e *Env) BoxHint(box string) string {
	def := ""
	if e.DefaultBox != nil {
		def, _ = e.DefaultBox()
	}
	return render.ClientHint(box, def == box)
}

// boxHints: a command a client runs over ssh -t (--client-box=NAME) writes its `sudo abox VERB` hints in that
// machine's form, `abox -b NAME VERB`, on its streams that are a terminal: the client's, which the client cannot
// rewrite (they reach it straight). Its lines only (standard output and error, a coloured line): never a JSON answer,
// nor what a picker or a child (an editor) draws there. done flushes them.
func (e *Env) boxHints(out, err bool) (done func()) {
	if e.ClientBox == "" || !out && !err {
		return func() {}
	}
	to := render.ClientHint(e.ClientBox, false)
	var held []*render.HintWriter
	hinted := func(w io.Writer) io.Writer {
		h := render.NewHintWriter(w, to)
		held = append(held, h)
		return h
	}
	if out {
		e.Out = hinted(e.Out)
		if e.TermOut != nil {
			e.lines = hinted(e.TermOut)
		}
	}
	if err {
		e.Err = hinted(e.Err)
	}
	return func() {
		for _, h := range held {
			_ = h.Close()
		}
	}
}

// lineTerm: where a coloured line goes (TermOut, or its hinted form: boxHints).
// PaintOut: where a Painted result is drawn and how (the run's own choice): the terminal's line writer and its colours
// on a coloured terminal, else standard output, plain. A command that draws as it goes (abox ask) draws there.
func (e *Env) PaintOut() (io.Writer, ui.Paint) {
	p := ui.PaintFor(e.Getenv, e.OutTTY)
	if !p.Plain && e.TermOut != nil {
		return e.lineTerm(), p
	}
	return e.Out, ui.Paint{Plain: true, ASCII: p.ASCII}
}

func (e *Env) lineTerm() io.Writer {
	if e.lines != nil {
		return e.lines
	}
	return e.TermOut
}

// RelayHints: e's session with `sudo abox VERB` hints rewritten to this machine's command; done flushes.
func (e *Env) RelayHints(box string, out bool) (s sys.Session, done func()) {
	to := e.BoxHint(box)
	s = e.Session
	hout, herr := render.NewHintWriter(s.Out, to), render.NewHintWriter(s.Err, to)
	s.Err = herr
	if out {
		s.Out = hout
	}
	return s, func() { _ = hout.Close(); _ = herr.Close() }
}
