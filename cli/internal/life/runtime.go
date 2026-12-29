package life

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/hostpkg"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The tool tree. Everything is idempotent and root's; the copies into the tree never keep the source's owner, Node's
// archive is unpacked as root's, and chown and chmod never follow a link.

var RuntimeTools = []string{"agentd-wrapper", "web-wrapper", "workspace-helper"}

type Runtime struct {
	Ctx          context.Context
	S            sys.Session
	P            box.Paths
	Box          *apply.Box
	Inst         *sys.InstanceFile
	Test         bool
	Src          string
	Exe, Version string
}

func (r *Runtime) ctx() context.Context {
	if r.Ctx != nil {
		return r.Ctx
	}
	return context.Background()
}

func (r *Runtime) info(format string, args ...any) { r.Box.Info(format, args...) }

func (r *Runtime) has(name string) bool {
	_, err := sys.LookPath(name, r.S.Getenv("PATH"))
	return err == nil
}

func (r *Runtime) require(names ...string) error {
	var missing []string
	for _, n := range names {
		if !r.has(n) {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing command(s): %s", strings.Join(missing, " "))
	}
	return nil
}

func (r *Runtime) tool(c sys.Cmd) bool {
	if c.Stdout == nil {
		c.Stdout = r.S.Out
	}
	if c.Stderr == nil {
		c.Stderr = r.S.Err
	}
	res, err := r.S.Runner.Run(r.ctx(), c)
	return err == nil && res.OK()
}

// rsync never keeps the source's owner or group (`npm ci` then runs as root in the tree); the runner, config and
// units copies also drop group and others' write.
func (r *Runtime) rsync(src, dst string, extra ...string) error {
	args := append([]string{"-a", "--no-owner", "--no-group", "--delete"}, extra...)
	args = append(args, src+"/", dst+"/")
	if !r.tool(sys.Cmd{Name: "rsync", Args: args, Timeout: sys.TimeoutPackages}) {
		return fmt.Errorf("rsync of %s to %s failed", src, dst)
	}
	return nil
}

func (r *Runtime) nodeDir() string { return filepath.Join(r.P.Tree, "node", "v"+r.P.NodeVersion) }

func (r *Runtime) NodeBin() string { return filepath.Join(r.nodeDir(), "bin") }

func (r *Runtime) Node() error {
	if err := r.require("rsync", "tar"); err != nil {
		return err
	}
	node := filepath.Join(r.NodeBin(), "node")
	switch {
	case sys.Executable(node):
		r.info("Node %s already installed", r.P.NodeVersion)
	case r.Test:
		r.info("test mode: linking the host Node as %s", r.P.NodeVersion)
		if err := r.S.FS.EnsureDir(r.NodeBin(), 0o755); err != nil {
			return err
		}
		for _, prog := range []string{"node", "npm"} {
			host, err := sys.LookPath(prog, r.S.Getenv("PATH"))
			if err != nil {
				if prog == "node" {
					return errors.New("test mode: no node on PATH to link")
				}
				continue
			}
			// an upgrade has node/current of the box first on its PATH: a link to that would lead to itself
			if err := r.link(realPath(r.S.FS, host), filepath.Join(r.NodeBin(), prog)); err != nil {
				return err
			}
		}
	default:
		r.info("installing Node %s", r.P.NodeVersion)
		k := &hostpkg.Packages{Ctx: r.Ctx, S: r.S, P: r.P, Box: r.Box, Inst: r.Inst}
		if err := k.Node(r.nodeDir()); err != nil {
			return err
		}
	}

	if err := r.link(r.nodeDir(), filepath.Join(r.P.Tree, "node", "current")); err != nil {
		return err
	}
	if err := r.rootTree(r.nodeDir()); err != nil {
		return err
	}
	if !r.tool(sys.Cmd{Name: node, Args: []string{"--version"}, Stdout: io.Discard, Timeout: sys.TimeoutQuick}) {
		return fmt.Errorf("Node %s does not run", r.P.NodeVersion)
	}
	// for the update from 0.43.1: its Node was in nvm's folder
	if err := r.S.FS.RemoveAll(filepath.Join(r.P.Tree, "nvm")); err != nil {
		return err
	}
	return nil
}

func (r *Runtime) link(target, link string) error { return swapLink(r.S.FS, target, link) }

func swapLink(files sys.FS, target, link string) error {
	if info, err := files.Lstat(link); err == nil && info.IsDir() {
		link = filepath.Join(link, filepath.Base(target))
	}
	tmp := filepath.Join(filepath.Dir(link), "."+filepath.Base(link)+".abox-link")
	_ = files.Remove(tmp)
	if err := files.Symlink(target, tmp); err != nil {
		return fmt.Errorf("could not link %s: %w", link, err)
	}
	if err := files.Rename(tmp, link); err != nil {
		_ = files.Remove(tmp)
		return fmt.Errorf("could not link %s: %w", link, err)
	}
	return nil
}

// rootTree never goes through a link: a link is given to root itself and its target is left alone.
func (r *Runtime) rootTree(dirs ...string) error {
	for _, dir := range dirs {
		if err := r.rootEntry(dir); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) rootEntry(path string) error {
	info, err := r.S.FS.Lstat(path)
	if err != nil {
		return err
	}
	if r.Box.Owners {
		if err := r.S.FS.Lchown(path, 0, 0); err != nil {
			return err
		}
		// chown clears S_ISUID (and S_ISGID with group execute) of a file: the chmod below works on what the chown left
		if info, err = r.S.FS.Lstat(path); err != nil {
			return err
		}
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	if perm := info.Mode().Perm(); perm&0o022 != 0 {
		if err := r.S.FS.Chmod(path, info.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)&^0o022); err != nil {
			return err
		}
	}
	if !info.IsDir() {
		return nil
	}
	entries, err := r.S.FS.ReadDir(path)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := r.rootEntry(filepath.Join(path, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) fileSum(path string) (string, error) {
	f, err := r.S.FS.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (r *Runtime) Runner() error {
	dir := filepath.Join(r.P.Tree, "runner")
	if err := r.Box.EnsureRootDir(dir, 0o755); err != nil {
		return err
	}
	if err := r.rsync(filepath.Join(r.Src, "runner"), dir, "--chmod=go-w", "--exclude", "node_modules", "--exclude", "test", "--exclude", "spike",
		"--exclude", "dev"); err != nil {
		return err
	}
	lock, err := r.fileSum(filepath.Join(r.Src, "runner", "package-lock.json"))
	if err != nil {
		return fmt.Errorf("could not hash %s/runner/package-lock.json: %w", r.Src, err)
	}
	tsx := filepath.Join(dir, "node_modules", ".bin", "tsx")
	lockFile := filepath.Join(r.P.Tree, "runner.lock")
	recorded, _ := r.S.FS.ReadFile(lockFile)
	switch {
	case sys.Executable(tsx) && fileIn(r.S.FS, lockFile) && strings.TrimRight(string(recorded), "\n") == lock:
		r.info("runner dependencies up to date")
	case r.Test && dirIn(r.S.FS, filepath.Join(r.Src, "runner", "node_modules")):
		r.info("test mode: reusing the checkout node_modules")
		if err := r.S.FS.RemoveAll(filepath.Join(dir, "node_modules")); err != nil {
			return err
		}
		if err := r.link(filepath.Join(r.Src, "runner", "node_modules"), filepath.Join(dir, "node_modules")); err != nil {
			return err
		}
		if err := r.S.FS.CreateFile(lockFile, []byte(lock+"\n"), 0o644); err != nil {
			return err
		}
	default:
		// esbuild finds its program without its install script
		res, err := sys.RunNode(r.ctx(), r.S, sys.Cmd{Name: "npm", Args: []string{"ci", "--omit=dev", "--ignore-scripts", "--no-audit", "--no-fund"},
			Dir: dir, Env: []string{"PATH=" + filepath.Join(r.P.Tree, "node", "current", "bin") + ":" + r.S.Getenv("PATH")}, Stdout: io.Discard,
			Stderr: r.S.Err, Timeout: sys.TimeoutPackages})
		if err != nil || !res.OK() {
			return fmt.Errorf("npm ci failed under %s", dir)
		}
		if err := r.S.FS.CreateFile(lockFile, []byte(lock+"\n"), 0o644); err != nil {
			return err
		}
	}
	if !sys.Executable(tsx) {
		return fmt.Errorf("tsx was not installed under %s", dir)
	}
	return r.rootTree(dir)
}

// noWebUI says why src cannot be installed when it has no built web UI: a box builds nothing.
func noWebUI(files sys.FS, src string) string {
	if fileIn(files, filepath.Join(src, "web", "dist", "index.html")) {
		return ""
	}
	return src + " has no built web UI. Run bash scripts/build.sh in it first, or use a release"
}

func (p *Preflight) checkWebUI() {
	if why := noWebUI(p.S.FS, p.Src); why != "" {
		p.line("fail", "web UI", why)
	}
}

func (r *Runtime) Web() error {
	dist := filepath.Join(r.Src, "web", "dist")
	if why := noWebUI(r.S.FS, r.Src); why != "" {
		return errors.New(why)
	}
	ui := filepath.Join(r.P.Tree, "web")
	if err := r.Box.EnsureRootDir(ui, 0o755); err != nil {
		return err
	}
	if err := r.rsync(dist, ui, "--chmod=D0755,F0644"); err != nil {
		return err
	}
	// for the update from 0.43.1: its `abox web update` left these beside the UI
	for _, aside := range []string{".prev", ".new", ".swap"} {
		if err := r.S.FS.RemoveAll(ui + aside); err != nil {
			return err
		}
	}
	return r.rootTree(ui)
}

func (r *Runtime) installRoot(src, dst string, mode fs.FileMode) error {
	data, err := r.S.FS.ReadFile(src)
	if err != nil {
		return fmt.Errorf("could not stage %s", dst)
	}
	return r.Box.WriteRoot(dst, data, mode)
}

func (r *Runtime) Binary() error {
	raw, _ := r.S.FS.ReadFile(filepath.Join(r.Src, "VERSION"))
	version := strings.Join(strings.Fields(string(raw)), "")
	if r.Exe == "" || r.Version != version {
		return fmt.Errorf("the abox binary %s does not run as abox %s", r.Exe, version)
	}
	// the installed binary is never this install's: installing it over itself would drop a fallback build
	if installed := filepath.Join(r.P.Bin, "abox"); realPath(r.S.FS, r.Exe) == realPath(r.S.FS, installed) {
		return fmt.Errorf("the abox binary that runs is the installed %s, not this release's build. Build it with scripts/build.sh, or install from a release tree, then run the installer again", installed)
	}
	return r.installRoot(r.Exe, filepath.Join(r.P.Bin, "abox"), 0o755)
}

func (r *Runtime) Tools() error {
	for _, name := range RuntimeTools {
		src := filepath.Join(r.Src, "bin", name)
		if !fileIn(r.S.FS, src) {
			continue
		}
		if err := r.installRoot(src, filepath.Join(r.P.Bin, name), 0o755); err != nil {
			return err
		}
	}
	if err := r.Binary(); err != nil {
		return err
	}
	for _, f := range []string{"README.md", "VERSION"} {
		if err := r.installRoot(filepath.Join(r.Src, f), filepath.Join(r.P.Tree, f), 0o444); err != nil {
			return err
		}
	}
	if err := r.installLink(filepath.Join(r.P.Bin, "abox"), filepath.Join(r.P.LocalBin, "abox")); err != nil {
		return err
	}
	return r.Inst.Edit(func(in *box.Instance) error {
		in.AddFile(filepath.Join(r.P.LocalBin, "abox"), "symlink", filepath.Join(r.P.Bin, "abox"))
		return nil
	})
}

func (r *Runtime) installLink(target, link string) error {
	return installLink(r.S.FS, r.Box.Owners, target, link)
}

func installLink(files sys.FS, owners bool, target, link string) error {
	if dir := filepath.Dir(link); !dirIn(files, dir) {
		if err := files.EnsureDir(dir, 0o755); err != nil {
			return err
		}
	}
	if err := swapLink(files, target, link); err != nil {
		return err
	}
	if owners {
		return files.Lchown(link, 0, 0)
	}
	return nil
}

// Config copies the config, units, catalog and contracts' registry into the tree, so `config sync` never needs the
// checkout; the registry is world-readable (a dynamic user reads its contract's file).
func (r *Runtime) Config() error {
	if err := r.require("rsync"); err != nil {
		return err
	}
	for _, sub := range []string{"config", "systemd", "extensions", "contracts"} {
		dst := filepath.Join(r.P.Tree, sub)
		if err := r.Box.EnsureRootDir(dst, 0o755); err != nil {
			return err
		}
		if filepath.Clean(filepath.Join(r.Src, sub)) != filepath.Clean(dst) {
			if err := r.rsync(filepath.Join(r.Src, sub), dst, "--chmod=go-w"); err != nil {
				return err
			}
		}
	}
	return r.rootTree(filepath.Join(r.P.Tree, "config"), filepath.Join(r.P.Tree, "systemd"), filepath.Join(r.P.Tree, "extensions"),
		filepath.Join(r.P.Tree, "contracts"))
}

func (r *Runtime) Smoke() error {
	node := filepath.Join(r.P.Tree, "node", "current", "bin", "node")
	if !r.tool(sys.Cmd{Name: node, Args: []string{"--version"}, Timeout: sys.TimeoutQuick}) {
		return fmt.Errorf("%s --version failed", node)
	}
	res, err := sys.RunNode(r.ctx(), r.S, sys.Cmd{Name: filepath.Join(r.P.Tree, "runner", "node_modules", ".bin", "tsx"),
		Args: []string{filepath.Join(r.P.Tree, "runner", "src", "agentd.ts"), "--help"}, Stderr: r.S.Err, Timeout: sys.TimeoutTool})
	lines := strings.SplitAfterN(string(res.Stdout), "\n", 3)
	if len(lines) > 2 {
		lines = lines[:2]
	}
	_, _ = io.WriteString(r.S.Out, strings.Join(lines, ""))
	if err != nil || !res.OK() {
		return errors.New("the runner does not run (agentd.ts --help failed)")
	}
	if !r.tool(sys.Cmd{Name: filepath.Join(r.P.Bin, "abox"), Args: []string{"version"}, Stdout: io.Discard, Timeout: sys.TimeoutQuick}) {
		return errors.New("abox does not run")
	}
	if !fileIn(r.S.FS, filepath.Join(r.P.Tree, "web", "index.html")) {
		return fmt.Errorf("the web UI was not installed (%s)", filepath.Join(r.P.Tree, "web", "index.html"))
	}
	return nil
}
