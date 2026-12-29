// Package adminfiles is the admin's files on the box, under one lock and backup model.
package adminfiles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

type Target struct {
	Path    string
	LockID  string
	Initial []byte
	Mode    fs.FileMode
	Check   func(ctx context.Context, data []byte) []string
}

type Flow struct {
	Env       *flow.Env
	Admin     sys.Admin
	InProcess func(ctx context.Context, e *flow.Env) error

	// made are the directories Held.Write created, in order: a discarded new file takes them away again
	made []string
}

type Holder struct {
	User      string `json:"user"`
	PID       int    `json:"pid"`
	SSHClient string `json:"ssh_client,omitempty"`
	Since     string `json:"since"`
	Via       string `json:"via,omitempty"`
}

type BusyError struct{ Words string }

func (e *BusyError) Error() string { return e.Words }

// owner is the admin's uid and gid when abox runs as root for a non-root admin; ok is false otherwise.
type owner struct {
	uid, gid int
	ok       bool
}

func (f *Flow) Run(ctx context.Context, t Target) error {
	f.made = nil
	// Ctrl-C belongs to the editor while it runs: the flow carries on after it whatever the terminal sent
	ctx = context.WithoutCancel(ctx)
	e := f.Env
	h, err := f.Hold(ctx, t.LockID, t.Path, Holder{})
	if err != nil {
		return err
	}
	defer h.Release()

	before, existed, err := h.Keep(t.Path)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", t.Path, err)
	}
	if !existed {
		if t.Initial == nil {
			return fmt.Errorf("no file at %s", t.Path)
		}
		if err := h.Write(t.Path, t.Initial, t.mode()); err != nil {
			return err
		}
	}
	made := f.made
	restore := func() error {
		if existed {
			return h.Write(t.Path, before, t.mode())
		}
		if err := h.Remove(t.Path); err != nil {
			return err
		}
		// an empty skills/NAME/ left behind would block every apply
		for i := len(made) - 1; i >= 0; i-- {
			_ = h.home.Remove(made[i])
		}
		return nil
	}

	for {
		if err := f.EditFile(ctx, t.Path); err != nil {
			if !existed {
				_ = restore()
			}
			return err
		}
		after, there, err := h.Keep(t.Path)
		if existed && there && bytes.Equal(after, before) {
			fmt.Fprintln(e.Out, "no change")
			return nil
		}
		var problems []string
		switch {
		case err != nil:
			return fmt.Errorf("cannot read %s: %w", t.Path, err)
		case !there:
			problems = []string{t.Path + ": the file is gone"}
		case t.Check != nil:
			problems = t.Check(ctx, after)
		}
		if problems == nil {
			break
		}
		fmt.Fprintln(e.Err, strings.Join(problems, "\n"))
		answer, err := e.Prompt.Ask("Edit the file again or discard your changes? [E/d] ")
		if err != nil {
			if errors.Is(err, sys.ErrInterrupted) {
				fmt.Fprintf(e.Err, "abox: stopped. %s keeps the editor's changes, but they were not applied\n", t.Path)
				return flow.Exit(130)
			}
			return fmt.Errorf("%s keeps the editor's changes, but they were not applied: %w", t.Path, err)
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "d", "discard":
			// another command may have written it meanwhile: putting the old copy back would undo that
			if now, there, _ := h.Keep(t.Path); there && !bytes.Equal(now, after) {
				return fmt.Errorf("%s changed while the question was open, so it was left as it is and not applied", t.Path)
			}
			if err := restore(); err != nil {
				return fmt.Errorf("could not restore %s: %w", t.Path, err)
			}
			if existed {
				fmt.Fprintf(e.Out, "discarded: %s is as it was\n", t.Path)
			} else {
				fmt.Fprintf(e.Out, "discarded: %s removed\n", t.Path)
			}
			return nil
		}
	}
	return f.apply(ctx, t.Path+" is saved")
}

func (t Target) mode() fs.FileMode {
	if t.Mode == 0 {
		return 0o600
	}
	return t.Mode
}

func (f *Flow) root() bool { return f.Env.IsRoot != nil && f.Env.IsRoot() }

func (f *Flow) test() bool { return testhooks.Test(f.Env.Getenv) }

func (f *Flow) owner(ctx context.Context) (owner, error) {
	if !f.root() || f.Admin.User == "root" || f.test() {
		return owner{}, nil
	}
	entry, ok := sys.LookupPasswd(ctx, f.Env.Runner, f.Admin.User)
	if !ok {
		return owner{}, fmt.Errorf("cannot resolve the admin account %s", f.Admin.User)
	}
	uid, err1 := strconv.Atoi(entry.UID)
	gid, err2 := strconv.Atoi(entry.GID)
	if err1 != nil || err2 != nil {
		return owner{}, fmt.Errorf("the admin account %s has no numeric uid and gid", f.Admin.User)
	}
	return owner{uid: uid, gid: gid, ok: true}, nil
}

type Removal struct {
	Paths  []string
	LockID string
	What   string
}

func (f *Flow) Remove(ctx context.Context, r Removal) error {
	ctx = context.WithoutCancel(ctx)
	e := f.Env
	h, err := f.Hold(ctx, r.LockID, r.Paths[0], Holder{})
	if err != nil {
		return err
	}
	defer h.Release()
	answer, err := e.Prompt.Ask(fmt.Sprintf("Remove %s (%s)? [y/N] ", r.What, strings.Join(r.Paths, ", ")))
	if err != nil {
		if errors.Is(err, sys.ErrInterrupted) {
			fmt.Fprintln(e.Err, "abox: stopped. Nothing was removed")
			return flow.Exit(130)
		}
		return err
	}
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		fmt.Fprintln(e.Out, "not removed")
		return nil
	}
	for _, p := range r.Paths {
		if err := h.RemoveAll(p); err != nil {
			return fmt.Errorf("could not remove %s: %w", p, err)
		}
	}
	fmt.Fprintf(e.Out, "removed %s\n", r.What)
	return f.apply(ctx, r.What+" is removed")
}

func Editor(e *flow.Env) string {
	editor := e.Getenv("VISUAL")
	if editor == "" {
		editor = e.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
		if _, err := sys.LookPath("sensible-editor", e.Getenv("PATH")); err == nil {
			editor = "sensible-editor"
		}
	}
	return editor
}

func (f *Flow) EditFile(ctx context.Context, path string) error {
	e := f.Env
	editor := Editor(e)
	program, args := editor, []string{path}
	if f.root() && f.Admin.User != "root" && !f.test() {
		// root edits the admin's file as the admin: the file stays theirs, and root's editor settings do not apply
		program, args = "runuser", []string{"-u", f.Admin.User, "--", "env", "HOME=" + f.Admin.Home, "USER=" + f.Admin.User, editor, path}
	}
	res, err := e.Runner.Run(ctx, sys.Cmd{Name: program, Args: args, Stdin: e.In, Stdout: e.TermOut, Stderr: e.TermErr})
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, sys.ErrNotFound) {
			return fmt.Errorf("could not run the editor %q because it was not found. Set VISUAL or EDITOR to one program", editor)
		}
		return fmt.Errorf("could not run the editor %q: %w", editor, err)
	}
	if !res.OK() {
		return fmt.Errorf("the editor %q exited with status %d. %s keeps the editor's changes, but they were not applied", editor, res.ExitCode, path)
	}
	return nil
}

func (f *Flow) apply(ctx context.Context, done string) error {
	e := f.Env
	if f.root() {
		if f.InProcess == nil {
			return ConfirmApply(ctx, e)
		}
		return f.InProcess(ctx, e)
	}
	exe := "abox"
	if e.Executable != nil {
		if path, err := e.Executable(); err == nil && path != "" {
			exe = path
		}
	}
	res, err := e.Runner.Run(ctx, sys.Cmd{Name: "sudo", Args: []string{exe, "config", "sync"},
		Stdin: e.In, Stdout: e.TermOut, Stderr: e.TermErr})
	if err != nil {
		return fmt.Errorf("could not run sudo abox config sync: %w. Run sudo abox config sync yourself", err)
	}
	if !res.OK() {
		if res.ExitCode == 130 {
			return flow.Exit(130)
		}
		// Ctrl-C at sudo's password, a refused password, a failed apply: the edit stays, said once
		fmt.Fprintf(e.Err, "abox: %s. Run sudo abox config sync when you are ready\n", done)
		if res.ExitCode > 0 {
			return flow.Exit(res.ExitCode)
		}
		return flow.Exit(1)
	}
	return nil
}

func ConfirmApply(ctx context.Context, e *flow.Env) error { return RunApply(ctx, e, "", false, true) }

func RunApply(ctx context.Context, e *flow.Env, file string, dry, confirm bool) error {
	b, source, err := ApplyBox(ctx, e, file)
	if err != nil {
		return err
	}
	if confirm {
		p := b.Plan(source)
		if !p.Valid {
			return flow.Exit(1)
		}
		answer, err := e.Prompt.Ask("Apply these changes? [Y/n] ")
		if err != nil {
			if errors.Is(err, sys.ErrInterrupted) {
				fmt.Fprintln(e.Err, "not applied. Run sudo abox config sync when you are ready")
				return flow.Exit(130)
			}
			return err
		}
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "" && a != "y" && a != "yes" {
			fmt.Fprintln(e.Out, "not applied. Run sudo abox config sync when you are ready")
			return nil
		}
		b.Expect = p.Digest
	}
	if dry {
		err = engine.Apply(ctx, b, source, true)
	} else {
		err = applyAudited(ctx, e, b, source, file)
	}
	if err != nil {
		if exit := StepExit(err); exit != nil {
			return exit
		}
		return err
	}
	return nil
}

func applyAudited(ctx context.Context, e *flow.Env, b *apply.Box, source, file string) error {
	var args map[string]any
	if file != "" {
		args = map[string]any{"file": file}
	}
	return applyAs(ctx, e, b, source, args)
}

func applyAs(ctx context.Context, e *flow.Env, b *apply.Box, source string, args map[string]any) error {
	return e.Audited(ctx, "config.apply", args, func() error {
		err := engine.Apply(ctx, b, source, false)
		if err != nil && !b.Started {
			return flow.RefusedWrite(err)
		}
		return err
	})
}

func ApplyBox(ctx context.Context, e *flow.Env, file string) (*apply.Box, string, error) {
	p, err := e.BoxPaths(ctx, true)
	if err != nil {
		return nil, "", err
	}
	e.WarnNoModel(p)
	source, admin, prompts := file, "", ""
	if source == "" {
		a, err := e.Admin(ctx, p)
		if err != nil {
			return nil, "", err
		}
		source, admin, prompts = a.File, apply.AdminSourceOf(e.Session.FS, p, a.Home), apply.PromptsSourceOf(a.Home)
	}
	b := apply.New(ctx, e.Session, p, e.IsRoot != nil && e.IsRoot())
	b.ProbeProgram = e.ProbeProgram(p)
	b.AdminSource = admin
	b.PromptsSource = prompts
	engine.UseExtensions(ctx, b)
	return b, source, nil
}

// ApplyEdit is `config sync` after a verb edited the admin's config; started false means the verb puts its edit back.
func ApplyEdit(ctx context.Context, e *flow.Env, ask bool, declined string) (started bool, err error) {
	b, source, err := ApplyBox(ctx, e, "")
	if err != nil {
		return false, err
	}
	p := b.Plan(source)
	if !p.Valid {
		return false, flow.Exit(1)
	}
	b.Expect = p.Digest
	if ask {
		answer, err := e.Prompt.Ask("Apply these changes? [Y/n] ")
		if err != nil {
			if errors.Is(err, sys.ErrInterrupted) {
				fmt.Fprintln(e.Err, declined)
				return false, flow.Exit(130)
			}
			return false, err
		}
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "" && a != "y" && a != "yes" {
			fmt.Fprintln(e.Out, declined)
			return false, nil
		}
	}
	// refused before its checks passed: nothing changed, the verb puts its edit back
	if err := applyAs(ctx, e, b, source, nil); err != nil {
		if exit := StepExit(err); exit != nil {
			return b.Started, exit
		}
		return b.Started, err
	}
	return true, nil
}

// StepExit is the silent exit of an already-said error: 1 after apply.ErrSaid, 130 after Ctrl-C at a question.
func StepExit(err error) error {
	switch {
	case errors.Is(err, apply.ErrSaid):
		return flow.Exit(1)
	case errors.Is(err, sys.ErrInterrupted):
		return flow.Exit(130)
	}
	return nil
}
