package flow

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Env is what a flow may touch; a command hands its flow a pointer to its cli.Env's, never a copy.
type Env struct {
	sys.Session

	IsRoot     func() bool
	Executable func() (string, error)

	InTTY, OutTTY, ErrTTY bool

	AuditWrite AuditWriter
	// BoxName is the box a client's run is for (`abox -b BOX`), empty on the box itself.
	BoxName string

	// Progress, set by a command converted to the short output (cli.Env.Quiet), is told each step as it happens; its
	// long lines then go to the command's details (sys.DetailsOf(Out)). nil: no steps, the lines say it all.
	Progress Progress
}

// Progress shows a flow's steps (the CLI's ui.Steps): a spinner while one runs, then the line that stays.
type Progress interface {
	// Start shows words while a step runs; end says how it went (ok, or a failure) in the words that stay.
	Start(words string) (end func(ok bool, words string))
	// Say is a line with nothing to wait for; Warn a short warning that stays visible, its command included.
	Say(words string)
	Warn(words string)
}

// Step runs fn as a step of e's progress (fn alone without one); fn's words are the step's line.
func (e *Env) Step(words string, fn func() (ok bool, said string)) bool {
	if e.Progress == nil {
		ok, _ := fn()
		return ok
	}
	end := e.Progress.Start(words)
	ok, said := fn()
	end(ok, said)
	return ok
}

func (e *Env) Warnf(format string, args ...any) {
	fmt.Fprintf(e.Err, "abox: warning: %s\n", fmt.Sprintf(format, args...))
}

func (e *Env) BoxPaths(ctx context.Context, account bool) (box.Paths, error) {
	var lookup box.AccountLookup
	if account {
		lookup = func(name string) (box.Account, bool) { return sys.LookupAccount(ctx, e.Runner, name) }
	}
	return box.PathsFromEnv(e.Getenv, lookup)
}

func (e *Env) HasCred(p box.Paths, name string) bool {
	return (&sys.Credstore{FS: e.FS, Paths: p}).Has(name)
}

func (e *Env) Self(p box.Paths) string {
	if e.Executable != nil {
		if path, err := e.Executable(); err == nil && path != "" {
			return path
		}
	}
	return filepath.Join(p.Bin, "abox")
}

// ProbeProgram: a probe unit's private /tmp hides a tree in $TMPDIR, so it runs the installed copy of this build.
func (e *Env) ProbeProgram(p box.Paths) string {
	self := e.Self(p)
	installed := filepath.Join(p.Bin, "abox")
	if self == installed {
		return self
	}
	a, err := e.FS.ReadFile(installed)
	if err != nil {
		return self
	}
	b, err := e.FS.ReadFile(self)
	if err != nil || !bytes.Equal(a, b) {
		return self
	}
	return installed
}

func (e *Env) NoModelWarning(p box.Paths) string {
	config, err := e.FS.ReadFile(p.ConfigDeployed)
	if err != nil {
		return ""
	}
	if _, err := box.ParseDoc(config); err != nil {
		return "the deployed configuration " + p.ConfigDeployed + " is not valid JSON, so no work starts. Run sudo abox config sync"
	}
	return box.ModelWarning(config, func(name string) bool { return e.HasCred(p, name) })
}

func (e *Env) WarnNoModel(p box.Paths) {
	if w := e.NoModelWarning(p); w != "" {
		e.Warnf("%s", w)
	}
}

func (e *Env) Admin(ctx context.Context, p box.Paths) (sys.Admin, error) {
	return sys.AdminOf(ctx, e.Session, p, e.IsRoot != nil && e.IsRoot())
}
