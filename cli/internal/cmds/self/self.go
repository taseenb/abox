// Package self holds `abox self version` and `abox update`: the binary is checked against the release's SHA256SUMS
// before anything runs, the new one is tried before it replaces the old, and the old stays as abox.prev (`--rollback`).
package self

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/exttree"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/life"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

func Register(reg *cli.Registry, upgradeBox BoxUpgrader) {
	reg.Add(versionCommand(), updateCommand(upgradeBox))
}

const maxBinary = 64 << 20

type Info struct {
	Version  string `json:"version"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Path     string `json:"path"`
	Previous bool   `json:"previous"`
}

func (i Info) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "abox %s (%s/%s)\n  at:        %s\n", i.Version, i.OS, i.Arch, i.Path)
	if i.Previous {
		fmt.Fprintln(w, "  previous:  abox.prev, next to it. Run abox update --rollback to restore it")
	} else {
		fmt.Fprintln(w, "  previous:  no previous binary")
	}
}

func executable(e *cli.Env) (string, error) {
	if e.Executable == nil {
		return "", errors.New("cannot tell where this binary is")
	}
	return e.Executable()
}

func versionCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:     []string{"self", "version"},
		Summary:  "show this binary's version, platform and path",
		Examples: []string{"abox self version --json"},
		Where:    cli.OnClient,
	}, func(_ context.Context, e *cli.Env, _ []string) (cli.Result, error) {
		path, err := executable(e)
		if err != nil {
			return nil, err
		}
		_, prevErr := e.FS.Stat(path + ".prev")
		return Info{Version: buildinfo.Version, OS: runtime.GOOS, Arch: runtime.GOARCH, Path: path, Previous: prevErr == nil}, nil
	})
}

type Updated struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Path   string `json:"path"`
	Kept   string `json:"previous"`
	Action string `json:"action"`
}

func (u Updated) Human(w io.Writer, _ *render.Renderer) {
	verb := "updated"
	if remote.Older(u.To, u.From) {
		verb = "downgraded"
	}
	switch u.Action {
	case "unchanged":
		fmt.Fprintf(w, "abox is already %s here: nothing was changed\n", u.To)
	case "would update":
		fmt.Fprintf(w, "abox would be %s here from %s to %s (--dry-run: nothing was downloaded or changed)\n", verb, u.From, u.To)
	case "rolled back":
		fmt.Fprintf(w, "abox is back to %s. The binary it replaced is kept as %s. Run abox update --rollback again to go back to it\n", u.To, u.Kept)
	default:
		fmt.Fprintf(w, "abox %s here from %s to %s. Run abox update --rollback to put the previous binary back\n", verb, u.From, u.To)
	}
}

type BoxUpgrader func(ctx context.Context, e *cli.Env, to remote.UpgradeTo) (cli.Result, error)

type updateRequest struct {
	version                           string
	rollback, clientOnly, dryRun, yes bool
}

func updateCommand(upgradeBox BoxUpgrader) *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"update"},
		Summary: "update abox here, then the box, to the newest release",
		Long: "The old binary stays as abox.prev. A refused " +
			"downgrade changes nothing here.",
		Examples:    []string{"abox update --version 1.0.0 --yes"},
		Where:       cli.Both,
		Remote:      cli.RemoteLocal,
		BoxOptional: true,
		NoJSON:      true,
	}, func(fs *flag.FlagSet, r *updateRequest) {
		fs.StringVar(&r.version, "version", "", "the `VERSION` to install (default: the newest)")
		fs.BoolVar(&r.rollback, "rollback", false, "put back abox.prev here")
		fs.BoolVar(&r.clientOnly, "client-only", false, "update this machine's binary only")
		fs.BoolVar(&r.dryRun, "dry-run", false, "show what would change")
		fs.BoolVar(&r.yes, "yes", false, "do not ask")
	}, func(ctx context.Context, e *cli.Env, r *updateRequest, args []string) (cli.Result, error) {
		if len(args) > 0 {
			return nil, flow.Usagef("update takes no arguments, got %q", args[0])
		}
		// quiet: a line per step, then the box's upgrade (its own steps), one summary
		q, done := e.Quiet()
		res, err := runUpdate(ctx, q, e, r, upgradeBox)
		return res, done(err)
	})
}

// runUpdate: e is quiet (cli.Env.Quiet), raw the command's Env, which the box's upgrade gets (it shows steps of its own).
func runUpdate(ctx context.Context, e, raw *cli.Env, r *updateRequest, upgradeBox BoxUpgrader) (cli.Result, error) {
	if r.rollback && (r.version != "" || r.dryRun) {
		return nil, flow.Usagef("--rollback puts back the previous binary, so it does not take --version or --dry-run")
	}
	want := ""
	if r.version != "" {
		v, err := remote.ReleaseVersion(r.version)
		if err != nil {
			return nil, flow.Usagef("--version: %v", err)
		}
		want = v
	}
	onBox := e.OnABox()
	if e.BoxName == "" && onBox {
		return updateThisBox(ctx, e, r, want)
	}
	if r.rollback {
		if e.BoxName != "" {
			fmt.Fprintf(e.Err, "abox: --rollback is this machine's binary only: %s is left as it is\n", e.BoxName)
		}
		path, err := executable(e)
		if err != nil {
			return nil, err
		}
		return rollBack(e, path)
	}
	toBox := e.BoxName != "" && !r.clientOnly
	if toBox && !r.yes && !r.dryRun && e.Getenv("ABOX_NON_INTERACTIVE") == "1" {
		return nil, errors.New("abox update asks before it upgrades the box, and prompts are off (ABOX_NON_INTERACTIVE=1). Pass --yes, --dry-run or --client-only")
	}
	if !onBox && (runtime.GOOS != "darwin" && runtime.GOOS != "linux" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		return nil, fmt.Errorf("there is no release binary for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	src := remote.NewReleaseReader(e.Session, "abox update")
	if want == "" {
		var err error
		if want, err = latest(e, src, ctx); err != nil {
			return nil, err
		}
	}
	if toBox && !onBox && !r.dryRun && remote.Older(want, buildinfo.Version) {
		return downgradeBoxFirst(ctx, e, raw, r, src, want, upgradeBox)
	}

	var client cli.Result
	if onBox {
		// -b OTHER on a box: this machine's abox is its box's, which `sudo abox update` replaces
		fmt.Fprintln(e.Err, "abox: this machine is a box, so abox -b BOX update does not replace this machine's abox. Run sudo abox update, without -b, to upgrade this machine")
	} else {
		u, err := updateBinary(ctx, e, src, want, r.dryRun)
		if err != nil {
			return nil, err
		}
		client = u
	}
	if !toBox {
		if e.BoxName == "" && !r.clientOnly {
			fmt.Fprintln(e.Err, "abox: no box was updated because no box is chosen or registered. Run abox -b BOX update, or register a box with abox add NAME user@host")
		}
		return client, nil
	}
	if upgradeBox == nil {
		return nil, errors.New("this build cannot upgrade a box")
	}
	if u, ok := client.(Updated); ok && u.Action != "updated" {
		// said now, as one line: what the box's upgrade asks and prints comes after it (an update's steps said it)
		u.Human(e.Out, e.Render)
	}
	return upgradeBox(ctx, raw, remote.UpgradeTo{Version: want, Reader: src, DryRun: r.dryRun, Yes: r.yes})
}

// latest is the newest release's version, found under a wait that leaves no line.
func latest(e *cli.Env, src *remote.ReleaseReader, ctx context.Context) (string, error) {
	var v string
	var err error
	e.Step("Looking for the newest release", func() (bool, string) {
		v, err = src.Latest(ctx)
		return err == nil, ""
	})
	return v, err
}

func updateBinary(ctx context.Context, e *cli.Env, src *remote.ReleaseReader, want string, dry bool) (Updated, error) {
	path, err := executable(e)
	if err != nil {
		return Updated{}, err
	}
	if want == buildinfo.Version {
		return Updated{From: buildinfo.Version, To: want, Path: path, Action: "unchanged"}, nil
	}
	if dry {
		return Updated{From: buildinfo.Version, To: want, Path: path, Action: "would update"}, nil
	}

	name := fmt.Sprintf("abox_%s_%s_%s", want, runtime.GOOS, runtime.GOARCH)
	var data []byte
	e.Step("Downloading abox "+want, func() (bool, string) {
		if data, err = src.Asset(ctx, want, name, maxBinary); err != nil {
			return false, "abox " + want + " was not downloaded"
		}
		return true, "Downloaded abox " + want + " · verified"
	})
	if err != nil {
		return Updated{}, err
	}
	if !looksLikeThisPlatform(runtime.GOOS, data) {
		return Updated{}, fmt.Errorf("%s is not an executable for %s (its checksum matches, so the release itself is wrong): not installed", name, runtime.GOOS)
	}
	var u Updated
	e.Step("Replacing "+path, func() (bool, string) {
		if u, err = replaceBinary(ctx, e, path, want, data); err != nil {
			return false, path + " was not replaced"
		}
		return true, "Replaced " + path + " · the previous kept as " + filepath.Base(u.Kept)
	})
	if err != nil {
		return Updated{}, err
	}
	installDocs(ctx, e, src, want, path)
	return u, nil
}

// replaceBinary puts data in path once it runs here and says it is abox want, the old binary kept as path.prev.
func replaceBinary(ctx context.Context, e *cli.Env, path, want string, data []byte) (Updated, error) {

	next, prev := path+".new", path+".prev"
	if err := e.FS.WriteFile(next, data, 0o755); err != nil {
		return Updated{}, notWritable(path, err)
	}
	done := false
	defer func() {
		if !done {
			_ = e.FS.Remove(next)
		}
	}()
	// tried before it replaces anything: a binary that cannot run here must not be the one that runs
	res, err := e.Runner.Run(ctx, sys.Cmd{Name: next, Args: []string{"version"}, Timeout: sys.TimeoutQuick})
	if err != nil || !res.OK() {
		return Updated{}, fmt.Errorf("the downloaded binary does not run here: %s. Nothing was installed or changed", firstLine(res, err))
	}
	if got := strings.TrimSpace(string(res.Stdout)); got != "abox "+want {
		return Updated{}, fmt.Errorf("the downloaded binary reports %q as its version, not abox %s. Nothing was installed or changed", got, want)
	}
	if err := e.FS.Rename(path, prev); err != nil {
		return Updated{}, notWritable(path, err)
	}
	if err := e.FS.Rename(next, path); err != nil {
		_ = e.FS.Rename(prev, path)
		return Updated{}, notWritable(path, err)
	}
	done = true
	return Updated{From: buildinfo.Version, To: want, Path: path, Kept: prev, Action: "updated"}, nil
}

// installDocs puts the release's docs in PREFIX/share/abox/docs; a missing site is a warning, not a failure.
func installDocs(ctx context.Context, e *cli.Env, src *remote.ReleaseReader, want, exe string) {
	name := remote.DocsAsset(want)
	dir := remote.DocsDirOf(exe)
	data, err := src.Asset(ctx, want, name, exttree.ReleaseLimits.Packed)
	if err != nil {
		e.Warnf("the docs site was not installed, and abox docs needs it: %v", err)
		return
	}
	parent := filepath.Dir(dir)
	if err := e.FS.EnsureDir(parent, 0o755); err != nil {
		e.Warnf("the docs site was not installed: %v", err)
		return
	}
	next, err := e.FS.MkdirTemp(parent, "docs.new.")
	if err != nil {
		e.Warnf("the docs site was not installed: %v", err)
		return
	}
	defer func() { _ = e.FS.RemoveAll(next) }()
	if err := exttree.Unpack(e.FS, bytes.NewReader(data), next, exttree.ReleaseLimits); err != nil {
		e.Warnf("the docs site was not installed: %s: %v", name, err)
		return
	}
	if _, err := e.FS.Stat(filepath.Join(next, "index.html")); err != nil {
		e.Warnf("the docs site was not installed: %s has no index.html", name)
		return
	}
	_ = e.FS.Chmod(next, 0o755)
	if err := e.FS.RemoveAll(dir); err != nil {
		e.Warnf("the docs site was not installed: %v", err)
		return
	}
	if err := e.FS.Rename(next, dir); err != nil {
		e.Warnf("the docs site was not installed: %v", err)
		return
	}
	fmt.Fprintf(sys.DetailsOf(e.Out), "installed the docs site in %s. Open it with abox docs\n", dir)
}

// updateThisBox is `sudo abox update` on a box: the checked release tree, unpacked into a root-owned directory, goes to
// the box's own upgrade, which snapshots and rolls back.
func updateThisBox(ctx context.Context, e *cli.Env, r *updateRequest, want string) (cli.Result, error) {
	const usage = "on a box: sudo abox update [--version VERSION] [--dry-run]"
	switch {
	case r.rollback:
		return nil, flow.Usagef("--rollback works on a client only. A box restores its own snapshot when an upgrade fails (%s)", usage)
	case r.clientOnly:
		return nil, flow.Usagef("--client-only works on a client only. %s", usage)
	case r.yes:
		return nil, flow.Usagef("--yes works on a client only, because the box's own upgrade does not ask. %s", usage)
	}
	if err := e.Require(cli.NeedRoot, "update"); err != nil {
		return nil, err
	}
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return nil, err
	}
	exe, err := executable(e)
	if err != nil {
		return nil, err
	}
	arch := remote.Arch(runtime.GOARCH)
	if arch != remote.ArchAmd64 && arch != remote.ArchArm64 {
		return nil, fmt.Errorf("there is no release for a box of architecture %s", runtime.GOARCH)
	}
	// the agents share the box's loopback and could serve a release for root to install: a mirror is the client's only
	if e.Getenv("ABOX_RELEASE_BASE") != "" {
		return nil, fmt.Errorf("ABOX_RELEASE_BASE is refused on a box. The box shares its loopback with the agents' account, which could serve " +
			"a release of its own there. Run abox update on your own machine, which reads the release there and sends it to the box, or " +
			remote.BoxSourceHint)
	}
	src := remote.NewReleaseReader(e.Session, "sudo abox update")
	src.OnBox = true
	if want == "" {
		if want, err = latest(e, src, ctx); err != nil {
			return nil, err
		}
	}
	installed := life.VersionOf(e.FS, p.Tree)
	if installed == want {
		return cli.Say("this box already runs abox %s: nothing was changed", want), nil
	}
	var tree remote.Tree
	e.Step("Downloading abox "+want, func() (bool, string) {
		if tree, err = src.Tree(ctx, want, arch); err != nil {
			return false, "abox " + want + " was not downloaded"
		}
		return true, "Downloaded abox " + want + " · verified"
	})
	if err != nil {
		return nil, err
	}
	dir, err := e.FS.MkdirTemp("", "abox-update.")
	if err != nil {
		return nil, fmt.Errorf("could not make a directory to unpack the release in: %w", err)
	}
	defer func() { _ = e.FS.RemoveAll(dir) }()
	// root's own files, 0644 or 0755: the box's upgrade refuses a source another account could change, and one the
	// extensions' sandboxed accounts cannot read (life.SandboxReadable): the folder is opened to 0755, as the client's
	// staging does (remote.scriptStage)
	if err := e.FS.Chmod(dir, 0o755); err != nil {
		return nil, fmt.Errorf("could not open the directory to unpack the release in: %w", err)
	}
	if err := exttree.Unpack(e.FS, bytes.NewReader(tree.Data), dir, exttree.ReleaseLimits); err != nil {
		return nil, fmt.Errorf("could not unpack release v%s (%v): nothing was changed", want, err)
	}
	from := "an unknown version"
	if installed != "" {
		from = "abox " + installed
	}
	fmt.Fprintf(sys.DetailsOf(e.Out), "upgrading this box from %s to abox %s (abox upgrade --source %s)\n", from, want, dir)
	// the box's own upgrade shows its steps; -v (and a client's terminal) go on to it
	args := append(e.Globals(e.ClientTerm, ""), "upgrade", "--source", dir)
	if r.dryRun {
		args = append(args, "--dry-run")
	}
	out, errw := e.Out, e.Err
	if e.TermOut != nil && e.TermErr != nil {
		out, errw = e.TermOut, e.TermErr
	}
	// never cut short from here: Ctrl-C reaches it from the terminal and it decides (rollback included)
	res, err := e.Runner.Run(context.WithoutCancel(ctx), sys.Cmd{Name: exe, Args: args, Stdin: e.In, Stdout: out, Stderr: errw})
	if err != nil {
		return nil, fmt.Errorf("could not run the box's upgrade: %w", err)
	}
	if !res.OK() {
		e.DropDetails() // the upgrade said its failure; the download's details do not explain it
		return nil, flow.Exit(res.ExitCode)
	}
	return nil, nil
}

func rollBack(e *cli.Env, path string) (cli.Result, error) {
	prev, swap := path+".prev", path+".swap"
	if _, err := e.FS.Stat(prev); err != nil {
		return nil, fmt.Errorf("there is no previous binary (%s): nothing to put back", prev)
	}
	if err := e.FS.Rename(path, swap); err != nil {
		return nil, notWritable(path, err)
	}
	if err := e.FS.Rename(prev, path); err != nil {
		_ = e.FS.Rename(swap, path)
		return nil, notWritable(path, err)
	}
	if err := e.FS.Rename(swap, prev); err != nil {
		return nil, fmt.Errorf("the previous binary is back, but the one it replaced is left as %s: %w", swap, err)
	}
	return Updated{To: "the previous binary", Path: path, Kept: prev, Action: "rolled back"}, nil
}

func notWritable(path string, err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("cannot write in %s (permission denied): run this as the user who owns it, or install into a directory of your own with install-client.sh --prefix ~/.local", filepath.Dir(path))
	}
	return fmt.Errorf("cannot replace %s: %w", path, err)
}

func firstLine(res sys.Result, err error) string {
	if err != nil {
		return err.Error()
	}
	msg := strings.TrimSpace(string(res.Stderr))
	if msg == "" {
		return fmt.Sprintf("exit %d", res.ExitCode)
	}
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	return msg
}

func looksLikeThisPlatform(goos string, b []byte) bool {
	switch goos {
	case "linux":
		return bytes.HasPrefix(b, []byte("\x7fELF"))
	case "darwin":
		return bytes.HasPrefix(b, []byte{0xcf, 0xfa, 0xed, 0xfe})
	}
	return false
}
