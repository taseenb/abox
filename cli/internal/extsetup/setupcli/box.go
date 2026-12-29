package setupcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extsetup"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

// A command that runs an extension's ops runs from a client (over ssh, as root) and on the box itself as root: there
// the same abox verbs run as this abox's children, a secret on the op's standard input only. The box itself is the
// zero remote.Box.

// Target: the box named (-b), or this box when none is, where the command (name) then needs root and an install.
func Target(e *cli.Env, c *remote.Client, name string) (remote.Box, error) {
	if e.BoxName == "" {
		return remote.Box{}, e.Require(cli.NeedRoot|cli.NeedInstalled, name)
	}
	return c.Box(e.BoxName)
}

// Where names the box in a step's words.
func Where(b remote.Box) string {
	if b.Name == "" {
		return "this box"
	}
	return b.Name
}

// Hint: the command for the box as it is typed here (`abox -b my-box `, or `sudo abox ` on the box itself).
func Hint(e *cli.Env, b remote.Box) string {
	if b.Name == "" {
		return "sudo abox "
	}
	return e.BoxHint(b.Name)
}

// Exec runs req on its box: over ssh, or on this box as this abox's child (already root), its output on s (a decoded
// request's captured), a non-zero exit an error with its code.
func Exec(ctx context.Context, c *remote.Client, e *cli.Env, s sys.Session, req remote.Request) (remote.Outcome, error) {
	if req.Box.Name != "" {
		return c.Exec(ctx, s, req)
	}
	if e.Executable == nil { // an Env that cannot name its own binary (a test's): an error, not a panic
		return remote.Outcome{}, errors.New("cannot find this abox: nothing names its executable")
	}
	self, err := e.Executable()
	if err != nil {
		return remote.Outcome{}, fmt.Errorf("cannot find this abox: %v", err)
	}
	args := slices.Concat(req.Global, req.Verb, req.Args)
	if req.Mode == remote.ModeDecode && !slices.Contains(args, "--json") {
		args = append(args, "--json")
	}
	var out bytes.Buffer
	cmd := sys.Cmd{Name: self, Args: args, Stdin: req.Stdin, Stdout: s.Out, Stderr: s.Err}
	if req.Mode == remote.ModeDecode {
		cmd.Stdout = &out
	}
	res, err := s.Runner.Run(ctx, cmd)
	if err != nil {
		return remote.Outcome{}, err
	}
	if !res.OK() {
		code := res.ExitCode
		if res.Signal != "" {
			code = sys.SignalExit(res.Signal)
		}
		return remote.Outcome{Stdout: out.Bytes()}, &remote.RemoteError{Code: code, Stdout: out.Bytes(), Shown: true,
			Message: fmt.Sprintf("abox %s exited %d", strings.Join(req.Verb, " "), code)}
	}
	return remote.Outcome{Stdout: out.Bytes()}, nil
}

// Box: the flow's driver on a box from this machine (or on the box itself): forms on this terminal, ops as root.
type Box struct {
	Client *remote.Client
	Env    *cli.Env
	Box    remote.Box
	ID     string
	// Ask: the forms' asker (nil: cli.Form on the terminal); a test's scripted answers.
	Ask func(ctx context.Context, e *cli.Env, title string, fields ...ui.Field) error
}

// Load reads the extension's view on the box (`abox ext ops ID --json`).
func (b *Box) Load(ctx context.Context) (extsetup.View, error) {
	out, err := b.Read(ctx, []string{"ext", "ops", b.ID})
	if err != nil {
		return extsetup.View{}, err
	}
	var v extsetup.View
	if err := json.Unmarshal(out, &v); err != nil {
		return extsetup.View{}, fmt.Errorf("the box's answer to `abox ext ops %s` is not what this client expects: %w", b.ID, err)
	}
	return v, nil
}

func (b *Box) Form(ctx context.Context, title string, fields ...ui.Field) error {
	if b.Ask != nil {
		return b.Ask(ctx, b.Env, title, fields...)
	}
	return cli.Form(ctx, b.Env, title, fields...)
}

func (b *Box) Wait(ctx context.Context, line string) error {
	ok := true
	return b.Form(ctx, line, ui.Field{Label: "Go on", Confirm: &ok})
}

func (b *Box) Op(ctx context.Context, op string, words []string, secret string, value []byte) error {
	req := remote.Request{From: b.Env, Box: b.Box, Verb: []string{"ext", "op", b.ID, op}, Args: slices.Clone(words),
		Mode: remote.ModePassthrough, Root: true}
	if secret != "" {
		req.Args, req.Stdin = append(req.Args, "--secret", secret+"=-"), bytes.NewReader(value)
	}
	if _, err := Exec(ctx, b.Client, b.Env, b.Env.Session, req); err != nil {
		return fmt.Errorf("%s failed on %s (%v). The box's message is above", ext.OpName(b.ID, op), b.Where(), err)
	}
	return nil
}

// Read runs verb on the box as root (an op's read) and returns its JSON.
func (b *Box) Read(ctx context.Context, verb []string) ([]byte, error) {
	return b.read(ctx, verb, true)
}

// readWords: the box's `ext words --json`, as the person: the box's record is theirs to read, so the lookup asks no
// sudo password; the word's verb asks it when it runs as root.
func (b *Box) readWords(ctx context.Context) ([]byte, error) {
	return b.read(ctx, []string{"ext", "words"}, false)
}

func (b *Box) read(ctx context.Context, verb []string, root bool) ([]byte, error) {
	out, err := Exec(ctx, b.Client, b.Env, b.Env.Session, remote.Request{From: b.Env, Box: b.Box, Verb: verb,
		Mode: remote.ModeDecode, Root: root})
	if err != nil {
		return nil, flow.WithExitCode(err)
	}
	return out.Stdout, nil
}

// Print shows the box's answer with this machine's hints.
func (b *Box) Print(ctx context.Context, verb []string) error {
	s, flush := b.Env.Session, func() {}
	if b.Box.Name != "" {
		s, flush = b.Env.RelayHints(b.Box.Name, true)
	}
	defer flush()
	_, err := Exec(ctx, b.Client, b.Env, s, remote.Request{From: b.Env, Box: b.Box, Verb: verb, Mode: remote.ModePassthrough, Root: true})
	return err
}

// ReadFile reads path on this machine (~/ is the home), refused past limit. The caller clears it.
func (b *Box) ReadFile(path string, limit int) (string, []byte, error) {
	path = strings.TrimSpace(path)
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		path = filepath.Join(b.Env.Getenv("HOME"), rest)
	}
	data, err := b.Env.FS.ReadFileLimit(path, int64(limit))
	switch {
	case errors.Is(err, sys.ErrTooLarge):
		clear(data)
		return path, nil, fmt.Errorf("%s is longer than %d bytes", path, limit-2)
	case err != nil:
		return path, nil, fmt.Errorf("cannot read %s: %v", path, err)
	}
	out := bytes.Clone(bytes.TrimSpace(data))
	clear(data)
	return path, out, nil
}

// Browse opens the box's web UI at path in this machine's browser: abox -b BOX web --detach --open PATH, this abox's
// child, its words (the browser opened, or the login link to open) on this terminal; the tunnel stays. On the box
// itself it opens nothing: the flow names the command.
func (b *Box) Browse(ctx context.Context, path string) (bool, error) {
	if b.Box.Name == "" {
		return false, nil
	}
	if b.Env.Executable == nil {
		return false, errors.New("cannot find this abox")
	}
	self, err := b.Env.Executable()
	if err != nil {
		return false, fmt.Errorf("cannot find this abox: %v", err)
	}
	res, err := b.Env.Runner.Run(ctx, sys.Cmd{Name: self, Args: []string{"-b", b.Box.Name, "web", "--detach", "--open", path},
		Stdout: b.Env.Out, Stderr: b.Env.Err})
	switch {
	case err != nil:
		return false, err
	case !res.OK():
		return false, fmt.Errorf("abox web exited %d", res.ExitCode)
	}
	return true, nil
}

func (b *Box) Hint() string  { return Hint(b.Env, b.Box) }
func (b *Box) Where() string { return Where(b.Box) }
