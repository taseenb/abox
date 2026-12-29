// Package deploy holds `abox install user@host` and `abox -b BOX upgrade`: a tree goes to a temp directory on the box
// and the box's installer runs as root. What it asks (a key, a token) is asked on the box's terminal through `ssh -t`:
// this client never sees it. sudo's password is the one it asks for itself (package remote).
package deploy

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

func Register(reg *cli.Registry, client *remote.Client) {
	d := &deploy{client: client}
	reg.Add(d.installCommand(), d.upgradeCommand())
}

type deploy struct {
	client *remote.Client
	// ask: the forms' asker (nil: cli.Form, on the terminal); a test's scripted answers
	ask func(ctx context.Context, e *cli.Env, title string, fields ...ui.Field) error
}

// form asks fields on e's terminal (cli.Form), or d.ask's.
func (d *deploy) form(ctx context.Context, e *cli.Env, title string, fields ...ui.Field) error {
	if d.ask != nil {
		return d.ask(ctx, e, title, fields...)
	}
	return cli.Form(ctx, e, title, fields...)
}

type sourceFlags struct {
	source, release string
	reader          *remote.ReleaseReader
}

func (f *sourceFlags) declare(fs *flag.FlagSet, or string) {
	fs.StringVar(&f.source, "source", "", "a checkout or unpacked release `DIR`")
	fs.StringVar(&f.release, "release", "", "the `VERSION` to download"+or)
}

// checkInstall is check for an install, which needs neither flag: it takes this client's own release. A build that is no
// release has none to take, so it asks for one.
func (f *sourceFlags) checkInstall() error {
	if f.source == "" && f.release == "" && !strings.Contains(buildinfo.Version, "-") {
		if v, err := remote.ReleaseVersion(buildinfo.Version); err == nil {
			f.release = v
		}
	}
	return f.check()
}

func (f *sourceFlags) check() error {
	switch {
	case f.source != "" && f.release != "":
		return flow.Usagef("pass --source or --release, not both")
	case f.source == "" && f.release == "":
		return flow.Usagef("choose where abox comes from: --source DIR (a checkout or unpacked release on this machine) or --release VERSION")
	case f.release != "":
		if _, err := remote.ReleaseVersion(f.release); err != nil {
			return flow.Usagef("--release: %v", err)
		}
	}
	return nil
}

func (f *sourceFlags) asArgs() string {
	if f.release != "" {
		return "--release " + f.release
	}
	return "--source " + f.source
}

// tree reads the tree the flags name for a box of arch. Quiet (e.Progress), a release's download is a step, a source's
// packing a wait, and what it found a detail; else they are lines on standard error.
func (f *sourceFlags) tree(ctx context.Context, e *cli.Env, arch remote.Arch) (remote.Tree, error) {
	var tree remote.Tree
	var err error
	said := e.Err
	if e.Progress != nil {
		said = sys.DetailsOf(e.Out)
	}
	if f.release != "" {
		version := "v" + strings.TrimPrefix(f.release, "v")
		reader := f.reader
		if reader == nil {
			reader = remote.NewReleaseReader(e.Session, "")
		}
		if e.Progress == nil {
			fmt.Fprintf(e.Err, "downloading and checking release %s ...\n", version)
		}
		e.Step("Downloading abox "+version, func() (bool, string) {
			if tree, err = reader.Tree(ctx, f.release, arch); err != nil {
				return false, "Could not download abox " + version
			}
			return true, "Downloaded abox " + version + " · checked against its SHA256SUMS"
		})
	} else {
		wait(e, "Packing "+f.source, func() { tree, err = remote.PackSource(ctx, e.Session, f.source, arch) })
	}
	if err == nil && tree.Binary != "" {
		fmt.Fprintf(said, "  the box's abox binary (linux/%s): %s\n", arch, tree.Binary)
	}
	return tree, err
}

// ended: cut off rather than finished (Ctrl-C 130, hangup, ssh's 255); it may still run on the box.
func ended(err error) bool {
	var re *remote.RemoteError
	if errors.As(err, &re) && re.NeverRan {
		return false // ssh said it never connected: nothing was started
	}
	code, ok := remote.ExitCodeOf(err)
	if !ok {
		return false
	}
	switch code {
	case 129, 130, 137, 143, 255:
		return true
	}
	return false
}

func cutOff(e *cli.Env, what, dest, dir, next string, err error) error {
	code, _ := remote.ExitCodeOf(err)
	if code == 0 {
		code = 130
	}
	fmt.Fprintf(e.Err, "abox: %s on %s was cut off and may still be running. Its unpacked source is still in %s on the box. %s\n", what, dest, dir, next)
	return &flow.ExitError{Code: code}
}

// unstage uses a context of its own: it runs after Ctrl-C too.
func (d *deploy) unstage(ctx context.Context, e *cli.Env, box remote.Box, dir string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := d.client.Unstage(ctx, e.Session, box, dir); err != nil {
		e.Warnf("could not remove %s on the box (%v). Remove it yourself", dir, err)
	}
}

func refuseHost(p remote.Platform, dest string, forInstall bool) error {
	if err := p.Supported(); err != nil {
		return fmt.Errorf("%s is not a box: %w", dest, err)
	}
	if !p.Sudo {
		return fmt.Errorf("sudo is not installed on %s. The installer needs it to run as root", dest)
	}
	if forInstall && p.User == "root" {
		return fmt.Errorf("%s logs in as root. Log in as the admin account that abox is installed for, not as root. That account needs sudo. Create it with adduser, then add it to the sudo group with usermod -aG sudo", dest)
	}
	return nil
}

func sizeOf(t remote.Tree) string {
	return fmt.Sprintf("%d files, %s packed", t.Files, render.Bytes(int64(len(t.Data))))
}

// wait runs fn under a spinner that leaves no line (quiet's Progress); fn alone without one.
func wait(e *cli.Env, words string, fn func()) {
	if e.Progress == nil {
		fn()
		return
	}
	end := e.Progress.Start(words)
	fn()
	end(true, "")
}

// say writes one step line with nothing to wait for (quiet's Progress); nothing without one.
func say(e *cli.Env, m ui.Mark, words string) {
	switch {
	case e.Progress == nil:
	case m == ui.Warn:
		e.Progress.Warn(words)
	default:
		e.Progress.Say(words)
	}
}
