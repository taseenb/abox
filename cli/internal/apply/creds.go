package apply

import (
	"errors"
	"fmt"
	"io"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// External inputs: the probe program (Box.ProbeProgram) and the --secret-file values (nil when none).

// ProbeTo runs `abox probe ARGS` in a unit that can decrypt only the credential; a probe that cannot run fails.
func (b *Creds) ProbeTo(out io.Writer, name, file string, setenv []string, args ...string) bool {
	ok, lines := b.probeLines(out, name, file, setenv, args...)
	if file == b.Store.File(name) {
		b.keepProbe(name, ok, lines, args)
	}
	return ok
}

func (b *Creds) probeOnly(out io.Writer, name, file string, setenv []string, args ...string) bool {
	res, err := sys.RunProbe(b.ctx(), b.S.Runner, b.S.FS, sys.ProbeRequest{
		Credential: name,
		File:       file,
		Setenv:     setenv,
		Exec:       append([]string{b.ProbeProgram, "probe"}, args...),
		Stdout:     out,
		Stderr:     b.S.Err,
	})
	if err != nil {
		fmt.Fprintf(b.S.Err, "probe: %v\n", err)
		return false
	}
	return res.OK()
}

func AskError(err error, name string) error {
	switch {
	case errors.Is(err, sys.ErrInterrupted):
		return sys.ErrInterrupted
	case errors.Is(err, sys.ErrNoInput):
		return fmt.Errorf("no %s was given. Pass one with --secret-file PATH", name)
	}
	return nil
}

func (b *Creds) NewValue(src *sys.SecretSource, name string, aliases []string) (secret.Secret, error) {
	for _, n := range append([]string{name}, aliases...) {
		if v, ok := src.Lookup(n); ok && v.Len() > 0 {
			return v, nil
		}
	}
	v, err := b.S.Prompt.Password("What is the new value of " + name + " (input hidden)? ")
	if err != nil {
		if quit := AskError(err, name); quit != nil {
			return secret.Secret{}, quit
		}
		// a file was given but holds no NAME=value line for this credential (a bare token is the usual cause): say so
		if src != nil {
			return secret.Secret{}, fmt.Errorf("the secret file has no %s= line. The file holds one NAME=value per line, so add \"%s=<value>\"", name, name)
		}
		return secret.Secret{}, errors.New("there is no terminal to ask for the value. Pass it with --secret-file PATH")
	}
	if v.Len() == 0 {
		return secret.Secret{}, errors.New("an empty value is not valid")
	}
	return v, nil
}

// Replace stages the new value, probes it, and only then puts it in place. false, nil: the probe refused it and the
// previous credential stays active.
func (b *Creds) Replace(src *sys.SecretSource, name, verb string, aliases []string, setenv []string, probe ...string) (bool, error) {
	value, err := b.NewValue(src, name, aliases)
	if err != nil {
		return false, err
	}
	staged, err := b.Store.Stage(name, ".rotate", value)
	value.Destroy()
	if err != nil {
		return false, fmt.Errorf("could not seal the %s credential", name)
	}
	return b.CommitAfterProbe(name, staged, verb, setenv, probe...)
}

// CommitAfterProbe probes the staged value (its lines: the details of a quiet command) and puts it in place only when it
// passes (false, nil: refused, discarded).
func (b *Creds) CommitAfterProbe(name, staged, verb string, setenv []string, probe ...string) (bool, error) {
	ok, lines := b.probeLines(sys.DetailsOf(b.S.Out), name, staged, setenv, probe...)
	if !ok {
		b.Store.Discard(staged)
		b.Warn("the new %s failed its test, so the previous credential is still active", name)
		return false, nil
	}
	if err := b.Store.Commit(name, staged); err != nil {
		return false, err
	}
	b.keepProbe(name, true, lines, probe)
	if box.KeyUntested(lines) {
		b.Info("%s %s (not tested)", verb, name)
	} else {
		b.Info("%s %s after a successful test", verb, name)
	}
	return true, nil
}

func (b *Creds) docker(args ...string) (sys.Result, bool) {
	res, err := b.S.Runner.Run(b.ctx(), sys.Cmd{Name: "docker", Args: args, Stderr: io.Discard, Timeout: sys.TimeoutTool})
	return res, err == nil && res.OK()
}

func (b *Creds) DockerAvailable() bool {
	res, err := b.S.Runner.Run(b.ctx(), sys.Cmd{Name: "docker", Args: []string{"info"}, Quiet: true})
	return err == nil && res.OK()
}

func (b *Creds) ImagePresent(ref string) bool {
	_, ok := b.docker("image", "inspect", ref)
	return ok
}

func (b *Creds) ReplaceWith(name, verb string, value secret.Secret, setenv []string, probe ...string) (bool, error) {
	staged, err := b.Store.Stage(name, ".rotate", value)
	if err != nil {
		return false, fmt.Errorf("could not seal the %s credential", name)
	}
	return b.CommitAfterProbe(name, staged, verb, setenv, probe...)
}
