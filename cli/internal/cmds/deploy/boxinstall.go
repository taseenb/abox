package deploy

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/testhooks"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/creds"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/life"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The box's own install: `sudo abox install --source DIR` hands over to DIR's install.sh, which runs this binary's
// installer (life.Install) quietly, its steps drawn on this terminal or, with --client-term, on a client's.

// valueOptions: the install's options that take a value.
var valueOptions = map[string]bool{
	"source": true, "release": true, "repos": true, "name": true, "credential": true, "option": true,
	"admin-user": true, "model": true, "small-model": true, "log": true,
}

// boxInstall: the box's own `sudo abox install --source DIR` (no destination); with one it is the client's.
func boxInstall(args []string) bool {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "-help" {
		return false
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return i+1 == len(args)
		case !strings.HasPrefix(a, "-") || a == "-":
			return false
		case !strings.Contains(a, "=") && valueOptions[strings.TrimLeft(a, "-")]:
			i++
		}
	}
	return true
}

// runBoxInstall: exit 1 on refusal, 130 after a signal. --source must be the tree this binary was found in (ABOX_SRC).
func (d *deploy) runBoxInstall(ctx context.Context, e *cli.Env, args []string) int {
	if e.Getenv("ABOX_INSTALL_BOX") != "1" {
		return handOverInstall(e, args)
	}
	// removed whatever happens, a refusal included
	defer life.RemoveBootstrapBuild(e.FS, e.Getenv)
	o, err := life.ParseInstallArgs(args)
	if err != nil {
		fmt.Fprintf(e.Err, "abox: %s\n", strings.TrimPrefix(err.Error(), life.ErrInstallUsage.Error()+": "))
		return 1
	}
	src := o.Source
	if src == "" {
		src = e.Getenv("ABOX_SRC")
	}
	if !o.Help {
		abs, err := filepath.Abs(src)
		if err != nil || src == "" {
			fmt.Fprintf(e.Err, "abox: the installer needs --source TREE. Run sudo ./install.sh in a release tree instead\n")
			return 1
		}
		if info, err := e.FS.Stat(abs); err != nil || !info.IsDir() {
			fmt.Fprintf(e.Err, "abox: --source %s is not a directory\n", src)
			return 1
		}
		own := e.Getenv("ABOX_SRC")
		if own != "" && realDir(e.FS, own) != realDir(e.FS, abs) {
			fmt.Fprintf(e.Err, "abox: this installer belongs to the tree %s. Install %s with its own installer: sudo %s/install.sh\n", own, abs, abs)
			return 1
		}
		src = abs
	}
	exe := ""
	if e.Executable != nil {
		exe, _ = e.Executable()
	}
	// SIGPIPE handled (a dead tee must not kill the installer); INT, TERM, HUP cancel ctx: nothing new starts.
	pipe := make(chan os.Signal, 1)
	signal.Notify(pipe, syscall.SIGPIPE)
	defer signal.Stop(pipe)
	// quiet: a line per step (a spinner on this terminal, or on a client's: --client-term), the log behind -v
	e.Verbose, e.ClientTerm = e.Verbose || o.Verbose, e.ClientTerm || o.ClientTerm
	o.Verbose = e.Verbose
	steps := e.Steps()
	defer steps.Close()
	s := e.Session
	s.Out, s.Err = steps.Writer(e.Out), steps.Writer(e.Err)
	s.Runner = sys.StopAfter{Runner: e.Runner, Stop: ctx}
	s.HTTP = s.StopHTTPAfter(ctx)
	in := &life.Install{Ctx: context.WithoutCancel(ctx), S: s, Root: e.IsRoot != nil && e.IsRoot(), Test: testhooks.Test(e.Getenv),
		Src: src, Exe: exe, Version: buildinfo.Version, Opts: o, Stdin: e.In, Prompt: sys.TTYPrompter{}, Stop: ctx,
		Creds: creds.Installer{Env: &e.Env}, Progress: cli.Progress(steps)}
	rc := in.Run()
	steps.Close()
	if rc == 0 && !o.Help && !o.Check && !o.NonInteractive && !o.NoReposWizard && o.Repos == "" &&
		sys.PromptAvailable(e.Getenv, in.Prompt) {
		if p, err := e.BoxPaths(ctx, true); err != nil {
			return rc
		} else if offer, first := offersRepos(ctx, e.FS, p); first != "" {
			fmt.Fprintln(e.Out, first)
		} else if offer {
			reposLoop(ctx, e, in.Prompt, filepath.Join(p.Bin, "abox"), "sudo abox ", "repos", "add")
		}
	}
	return rc
}

// offersRepos: the repositories' wizard is offered to a box with none, and only when its repo host answers: with none,
// repos add cannot run (--ext none asks nothing). first: what to do before, for a host that cannot answer yet.
func offersRepos(ctx context.Context, f sys.FS, p box.Paths) (offer bool, first string) {
	cfg := apply.ReadConfig(f, p.ConfigDeployed)
	if len(cfg.RepoSlugs()) > 0 {
		return false, ""
	}
	h, err := sys.RepoHostOf(f, p.Root)
	if err != nil {
		return false, ""
	}
	if connect := engine.NotConnected(f, p, cfg, h.Provider); connect != "" {
		return false, connectFirst(apply.HostTitle(f, p, h.Provider), connect, "sudo abox ")
	}
	if _, err := h.Health(ctx); err != nil {
		return false, apply.HostTitle(f, p, h.Provider) + " cannot serve a repository yet: " + strings.TrimSuffix(sys.RepoHostWords(err), ".") +
			". Once it can, add a repository with sudo abox repos add"
	}
	return true, ""
}

// connectFirst: what the install says instead of offering a repository on a box not connected to its repo host.
func connectFirst(host, connect, hint string) string {
	return "The box is not connected to " + host + " yet. Run " + connect + ", then add a repository with " + hint + "repos add"
}

func handOverInstall(e *cli.Env, args []string) int {
	dir, rest := "", []string{}
	for i := 0; i < len(args); i++ {
		if args[i] == "--source" {
			if i+1 < len(args) {
				dir = args[i+1]
			} else {
				dir = ""
			}
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(e.Err, "abox: %s\n", fmt.Sprintf(format, a...))
		return 1
	}
	if dir == "" {
		return fail("abox install requires --source DIR (a checkout or unpacked release); ./install.sh passes its own directory")
	}
	if info, err := e.FS.Stat(dir); err != nil || !info.IsDir() {
		return fail("source directory not found: %s", dir)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fail("source directory not found: %s", dir)
	}
	installer := filepath.Join(abs, "install.sh")
	if info, err := e.FS.Stat(installer); err != nil || !info.Mode().IsRegular() {
		return fail("no installer at %s (is %s an abox checkout?)", installer, abs)
	}
	// the tree handed root must be writable only by root and the admin; the checked real path runs
	p, err := e.BoxPaths(context.Background(), true)
	if err != nil {
		return fail("%v", err)
	}
	real, err := life.TrustedSource(e.FS, e.Getenv, p.Home, abs, life.ServiceGroups(context.Background(), e.Runner, p.User))
	if err != nil {
		return fail("%v", err)
	}
	installer = filepath.Join(real, "install.sh")
	if err := e.Replace("bash", append([]string{installer}, rest...)); err != nil {
		return fail("could not run %s: %v", installer, err)
	}
	return 0
}

func realDir(files sys.FS, dir string) string {
	if r, err := files.Resolve(dir); err == nil {
		return r
	}
	return filepath.Clean(dir)
}
