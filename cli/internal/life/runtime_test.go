package life

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

type runtimeWorld struct {
	t              *testing.T
	run            *systest.FakeRunner
	p              box.Paths
	root, src, bin string
	env            map[string]string
	r              *Runtime
	out, err       bytes.Buffer
	failing        map[string]bool // commands that fail, by name
}

func newRuntimeWorld(t *testing.T) *runtimeWorld {
	t.Helper()
	root := t.TempDir()
	w := &runtimeWorld{t: t, run: &systest.FakeRunner{}, root: root, src: filepath.Join(root, "src"), bin: filepath.Join(root, "bin"),
		env: map[string]string{}, failing: map[string]bool{}}
	p, err := box.PathsFromEnv(func(k string) string {
		if k == "ABOX_ROOT" {
			return root
		}
		return ""
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.p = p
	w.env["PATH"] = w.bin
	for _, tool := range []string{"tar", "rsync", "node", "npm"} {
		writeTestFile(t, filepath.Join(w.bin, tool), "", 0o755)
	}
	for _, d := range []string{p.Bin, filepath.Join(p.Tree, "prompts"), filepath.Join(p.Tree, "node")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w.run.OnCmd(func(c sys.Cmd) bool { return w.failing[filepath.Base(c.Name)] }).Exits(1)
	w.run.On("npm", "ci").Responds(func(c sys.Cmd) sys.Result {
		writeTestFile(t, filepath.Join(c.Dir, "node_modules", ".bin", "tsx"), "", 0o755)
		return sys.Result{}
	})
	w.run.On("rsync")
	w.run.OnCmd(func(c sys.Cmd) bool { return filepath.Base(c.Name) == "node" }).Prints("v26.15.1\n")
	w.run.OnCmd(func(c sys.Cmd) bool { return filepath.Base(c.Name) == "tsx" }).Prints("usage: agentd\n  --once\n  --help\n")
	w.run.OnCmd(func(c sys.Cmd) bool { return c.Name == filepath.Join(p.Bin, "abox") })

	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: w.run, Getenv: func(k string) string { return w.env[k] }, Out: &w.out, Err: &w.err,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }}
	inst := initInstance(t, s, p, "tester", root+"/home/tester")
	w.r = &Runtime{Ctx: context.Background(), S: s, P: p, Box: apply.New(context.Background(), s, p, false), Inst: inst, Src: w.src}
	return w
}

func (w *runtimeWorld) text() string {
	return strings.ReplaceAll(w.out.String()+"--\n"+w.err.String(), w.root, "<ROOT>")
}

func (w *runtimeWorld) calls(name string) []sys.Cmd {
	var out []sys.Cmd
	for _, c := range w.run.Recorded() {
		if filepath.Base(c.Cmd.Name) == name {
			out = append(out, c.Cmd)
		}
	}
	return out
}

// ownTemp: c went through sys.RunNode, so it uses no shared temporary folder.
func ownTemp(c sys.Cmd) bool { return slices.Contains(c.Env, "TSX_DISABLE_CACHE=1") }

func describe(root string, c sys.Cmd) string {
	return strings.ReplaceAll(c.Describe(), root, "<ROOT>")
}

func TestNodeIsLinkedAsCurrent(t *testing.T) {
	w := newRuntimeWorld(t)
	w.r.S.HTTP = sys.StubViaRunner{}
	w.run.On(sys.StubHTTPProgram, "GET").Prints("200\nnot Node's archive")
	if err := w.r.Node(); err == nil || !strings.Contains(err.Error(), "checksum does not match") {
		t.Errorf("%v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(w.p.Tree, "node")); len(entries) > 0 {
		t.Errorf("a refused archive left %v", entries)
	}

	writeTestFile(t, filepath.Join(w.r.NodeBin(), "node"), "", 0o755)
	writeTestFile(t, filepath.Join(w.p.Tree, "nvm", "versions", "node", "v26.0.0", "bin", "node"), "old", 0o755)
	w.out.Reset()
	if err := w.r.Node(); err != nil || w.text() != "   Node 26.15.1 already installed\n--\n" {
		t.Errorf("%v %q", err, w.text())
	}
	if target, _ := os.Readlink(filepath.Join(w.p.Tree, "node", "current")); target != filepath.Join(w.p.Tree, "node", "v26.15.1") {
		t.Errorf("node/current -> %s", target)
	}
	if fileExists(filepath.Join(w.p.Tree, "nvm")) {
		t.Error("the Node of 0.43.1 is left")
	}

	w.failing["node"] = true
	if err := w.r.Node(); err == nil || err.Error() != "Node 26.15.1 does not run" {
		t.Errorf("%v", err)
	}
	_ = os.Remove(filepath.Join(w.bin, "tar"))
	if err := w.r.Node(); err == nil || err.Error() != "missing command(s): tar" {
		t.Errorf("%v", err)
	}
}

func TestNodeInATestLinksTheHostsNode(t *testing.T) {
	w := newRuntimeWorld(t)
	w.r.Test = true
	if err := w.r.Node(); err != nil {
		t.Fatal(err)
	}
	if w.text() != "   test mode: linking the host Node as 26.15.1\n--\n" {
		t.Errorf("%q", w.text())
	}
	for _, prog := range []string{"node", "npm"} {
		if target, _ := os.Readlink(filepath.Join(w.r.NodeBin(), prog)); target != realPath(w.r.S.FS, filepath.Join(w.bin, prog)) {
			t.Errorf("%s -> %s", prog, target)
		}
	}
}

func TestRootTreeNeverFollowsALink(t *testing.T) {
	w := newRuntimeWorld(t)
	dir := filepath.Join(w.root, "tree")
	writeTestFile(t, filepath.Join(dir, "sub", "f"), "x", 0o666)
	writeTestFile(t, filepath.Join(w.root, "outside"), "x", 0o666)
	if err := os.Chmod(filepath.Join(dir, "sub"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "sub", "f"), os.ModeSetuid|0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(w.root, "outside"), 0o666); err != nil {
		t.Fatal(err)
	}
	// a link's own mode is 0777 on Linux; macOS takes it from the umask, so the link is made under umask 0
	old := syscall.Umask(0)
	err := os.Symlink(filepath.Join(w.root, "outside"), filepath.Join(dir, "link"))
	syscall.Umask(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.r.rootTree(dir); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{filepath.Join(dir, "sub"): os.ModeDir | 0o755,
		filepath.Join(dir, "sub", "f"): os.ModeSetuid | 0o755, filepath.Join(w.root, "outside"): 0o666} {
		if info, err := os.Stat(path); err != nil || info.Mode() != want {
			t.Errorf("%s: %v %v, want %v", path, info.Mode(), err, want)
		}
	}
}

func TestRunnerAndItsLockedDependencies(t *testing.T) {
	w := newRuntimeWorld(t)
	lock := `{"lockfileVersion":3}`
	writeTestFile(t, filepath.Join(w.src, "runner", "package-lock.json"), lock, 0o644)
	if err := w.r.Runner(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	if c := w.calls("rsync"); len(c) != 1 || describe(w.root, c[0]) != "rsync -a --no-owner --no-group --delete --chmod=go-w --exclude node_modules --exclude test --exclude spike --exclude dev <ROOT>/src/runner/ <ROOT>/opt/abox/runner/" {
		t.Errorf("%v", c)
	}
	npm := w.calls("npm")
	if len(npm) != 1 || describe(w.root, npm[0]) != "npm ci --omit=dev --ignore-scripts --no-audit --no-fund" || npm[0].Dir != filepath.Join(w.p.Tree, "runner") ||
		!slices.Contains(npm[0].Env, "PATH="+filepath.Join(w.p.Tree, "node", "current", "bin")+":"+w.bin) || !ownTemp(npm[0]) {
		t.Errorf("npm: %+v", npm)
	}
	sum := sha256.Sum256([]byte(lock))
	if data, _ := os.ReadFile(filepath.Join(w.p.Tree, "runner.lock")); string(data) != hex.EncodeToString(sum[:])+"\n" {
		t.Errorf("%q", data)
	}
	w.out.Reset()
	if err := w.r.Runner(); err != nil || w.text() != "   runner dependencies up to date\n--\n" || len(w.calls("npm")) != 1 {
		t.Errorf("%v %q", err, w.text())
	}
	writeTestFile(t, filepath.Join(w.src, "runner", "package-lock.json"), lock+" ", 0o644)
	if err := w.r.Runner(); err != nil || len(w.calls("npm")) != 2 {
		t.Errorf("%v %d", err, len(w.calls("npm")))
	}

	for _, c := range []struct {
		name, want string
		setup      func(w *runtimeWorld)
	}{
		{"npm fails", "npm ci failed under <ROOT>/opt/abox/runner", func(w *runtimeWorld) { w.failing["npm"] = true }},
		{"no tsx", "tsx was not installed under <ROOT>/opt/abox/runner", func(w *runtimeWorld) {
			w.run = &systest.FakeRunner{}
			w.run.On("rsync")
			w.run.On("npm")
			w.r.S.Runner = w.run
		}},
		{"no lock", "could not hash <ROOT>/src/runner/package-lock.json", func(w *runtimeWorld) {
			_ = os.Remove(filepath.Join(w.src, "runner", "package-lock.json"))
		}},
	} {
		w := newRuntimeWorld(t)
		writeTestFile(t, filepath.Join(w.src, "runner", "package-lock.json"), lock, 0o644)
		c.setup(w)
		if err := w.r.Runner(); err == nil || !strings.HasPrefix(strings.ReplaceAll(err.Error(), w.root, "<ROOT>"), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}

	w = newRuntimeWorld(t)
	w.r.Test = true
	writeTestFile(t, filepath.Join(w.src, "runner", "package-lock.json"), lock, 0o644)
	writeTestFile(t, filepath.Join(w.src, "runner", "node_modules", ".bin", "tsx"), "", 0o755)
	if err := w.r.Runner(); err != nil || w.text() != "   test mode: reusing the checkout node_modules\n--\n" || len(w.calls("npm")) != 0 {
		t.Fatalf("%v %q", err, w.text())
	}
	if target, _ := os.Readlink(filepath.Join(w.p.Tree, "runner", "node_modules")); target != filepath.Join(w.src, "runner", "node_modules") {
		t.Errorf("node_modules -> %s", target)
	}
}

func TestWebReplacesTheWholeUI(t *testing.T) {
	w := newRuntimeWorld(t)
	if err := w.r.Web(); err == nil || strings.ReplaceAll(err.Error(), w.root, "<ROOT>") != "<ROOT>/src has no built web UI. Run bash scripts/build.sh in it first, or use a release" {
		t.Errorf("%v", err)
	}
	writeTestFile(t, filepath.Join(w.src, "web", "dist", "index.html"), "<html>", 0o644)
	for _, aside := range []string{".prev", ".new", ".swap"} {
		writeTestFile(t, filepath.Join(w.p.Tree, "web"+aside, "index.html"), "old", 0o644)
	}
	if err := w.r.Web(); err != nil {
		t.Fatal(err)
	}
	if c := w.calls("rsync"); len(c) != 1 || describe(w.root, c[0]) != "rsync -a --no-owner --no-group --delete --chmod=D0755,F0644 <ROOT>/src/web/dist/ <ROOT>/opt/abox/web/" {
		t.Errorf("%v", c)
	}
	for _, aside := range []string{".prev", ".new", ".swap"} {
		if fileExists(filepath.Join(w.p.Tree, "web"+aside)) {
			t.Errorf("web%s left", aside)
		}
	}
}

func (w *runtimeWorld) source() {
	writeTestFile(w.t, filepath.Join(w.src, "VERSION"), "1.2.3-dev\n", 0o644)
	writeTestFile(w.t, filepath.Join(w.src, "README.md"), "readme", 0o644)
	writeTestFile(w.t, filepath.Join(w.src, "bin", "abox"), "#!/usr/bin/env bash\n", 0o755)
	for _, name := range []string{"agentd-wrapper", "workspace-helper"} {
		writeTestFile(w.t, filepath.Join(w.src, "bin", name), name, 0o755)
	}
	for _, name := range []string{"bootstrap.sh", "install.sh", "upgrade.sh"} {
		writeTestFile(w.t, filepath.Join(w.src, "lib", name), name, 0o644)
	}
	writeTestFile(w.t, filepath.Join(w.root, "built", "abox"), "the binary", 0o755)
	w.r.Exe, w.r.Version = filepath.Join(w.root, "built", "abox"), "1.2.3-dev"
}

func TestToolsInstallTheTree(t *testing.T) {
	w := newRuntimeWorld(t)
	w.source()
	if err := w.r.Tools(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	if w.text() != "--\n" {
		t.Errorf("output:\n%s", w.text())
	}
	for path, want := range map[string]string{
		filepath.Join(w.p.Bin, "abox"):             "the binary",
		filepath.Join(w.p.Bin, "workspace-helper"): "workspace-helper",
		filepath.Join(w.p.Tree, "VERSION"):         "1.2.3-dev\n",
	} {
		if data, _ := os.ReadFile(path); string(data) != want {
			t.Errorf("%s: %q", path, data)
		}
	}
	if info, _ := os.Stat(filepath.Join(w.p.Tree, "README.md")); info == nil || info.Mode().Perm() != 0o444 {
		t.Errorf("README mode %v", info)
	}
	if target, _ := os.Readlink(filepath.Join(w.p.LocalBin, "abox")); target != filepath.Join(w.p.Bin, "abox") {
		t.Errorf("abox -> %s", target)
	}
	data, _ := os.ReadFile(w.p.Instance)
	if !strings.Contains(string(data), `"path": "`+filepath.Join(w.p.LocalBin, "abox")+`"`) {
		t.Errorf("the link is not recorded: %s", data)
	}

	w = newRuntimeWorld(t)
	w.source()
	w.r.Version = "1.2.2"
	if err := w.r.Tools(); err == nil || strings.ReplaceAll(err.Error(), w.root, "<ROOT>") != "the abox binary <ROOT>/built/abox does not run as abox 1.2.3-dev" {
		t.Errorf("%v", err)
	}
	if fileExists(filepath.Join(w.p.Bin, "abox")) {
		t.Errorf("installed a binary of another release")
	}
}

func TestInstallLinkKeepsAnExistingDirectorysMode(t *testing.T) {
	w := newRuntimeWorld(t)
	if err := os.MkdirAll(w.p.LocalBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(w.p.LocalBin, os.ModeSetgid|0o775); err != nil {
		t.Fatal(err)
	}
	if err := w.r.installLink("/x", filepath.Join(w.p.LocalBin, "abox")); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(w.p.LocalBin); info.Mode() != os.ModeDir|os.ModeSetgid|0o775 {
		t.Errorf("%v", info.Mode())
	}
}

func TestConfigAssets(t *testing.T) {
	w := newRuntimeWorld(t)
	if err := w.r.Config(); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range w.calls("rsync") {
		got = append(got, describe(w.root, c))
	}
	if !slices.Equal(got, []string{"rsync -a --no-owner --no-group --delete --chmod=go-w <ROOT>/src/config/ <ROOT>/opt/abox/config/",
		"rsync -a --no-owner --no-group --delete --chmod=go-w <ROOT>/src/systemd/ <ROOT>/opt/abox/systemd/",
		"rsync -a --no-owner --no-group --delete --chmod=go-w <ROOT>/src/extensions/ <ROOT>/opt/abox/extensions/",
		"rsync -a --no-owner --no-group --delete --chmod=go-w <ROOT>/src/contracts/ <ROOT>/opt/abox/contracts/"}) {
		t.Errorf("%q", got)
	}
	w = newRuntimeWorld(t)
	w.r.Src = w.p.Tree
	if err := w.r.Config(); err != nil || len(w.calls("rsync")) != 0 {
		t.Errorf("%v %d", err, len(w.calls("rsync")))
	}
}

func TestSmoke(t *testing.T) {
	w := newRuntimeWorld(t)
	writeTestFile(t, filepath.Join(w.p.Tree, "web", "index.html"), "x", 0o644)
	if err := w.r.Smoke(); err != nil || w.text() != "v26.15.1\nusage: agentd\n  --once\n--\n" {
		t.Errorf("%v %q", err, w.text())
	}
	if c := w.calls("tsx"); len(c) != 1 || !ownTemp(c[0]) {
		t.Errorf("tsx: %+v", c)
	}
	for _, c := range []struct{ fail, want string }{
		{"node", "<ROOT>/opt/abox/node/current/bin/node --version failed"},
		{"tsx", "the runner does not run (agentd.ts --help failed)"},
	} {
		w := newRuntimeWorld(t)
		w.failing[c.fail] = true
		if err := w.r.Smoke(); err == nil || strings.ReplaceAll(err.Error(), w.root, "<ROOT>") != c.want {
			t.Errorf("%s: %v", c.fail, err)
		}
	}
	w = newRuntimeWorld(t)
	w.run = &systest.FakeRunner{}
	w.run.OnCmd(func(c sys.Cmd) bool { return filepath.Base(c.Name) != "abox" })
	w.run.OnCmd(func(c sys.Cmd) bool { return c.Name == filepath.Join(w.p.Bin, "abox") }).Exits(1)
	w.r.S.Runner = w.run
	if err := w.r.Smoke(); err == nil || err.Error() != "abox does not run" {
		t.Errorf("%v", err)
	}
	w = newRuntimeWorld(t)
	if err := w.r.Smoke(); err == nil || strings.ReplaceAll(err.Error(), w.root, "<ROOT>") != "the web UI was not installed (<ROOT>/opt/abox/web/index.html)" {
		t.Errorf("%v", err)
	}
}

// `ln -sfn TARGET DIR` with DIR a real directory puts the link inside it (doctor.test.sh makes node/current one).
func TestLinkIntoADirectoryIsLns(t *testing.T) {
	w := newRuntimeWorld(t)
	dir := filepath.Join(w.p.Tree, "node", "current")
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := w.r.link("/opt/x/v26.15.1", dir); err != nil {
		t.Fatal(err)
	}
	if target, _ := os.Readlink(filepath.Join(dir, "v26.15.1")); target != "/opt/x/v26.15.1" {
		t.Errorf("-> %q", target)
	}
	other := filepath.Join(w.root, "other")
	if err := os.Symlink(filepath.Join(w.root, "src"), other); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(w.src, 0o755)
	if err := w.r.link("/opt/y", other); err != nil {
		t.Fatal(err)
	}
	if target, _ := os.Readlink(other); target != "/opt/y" {
		t.Errorf("-> %q", target)
	}
}

// chownClears is the kernel's chown as root sees it: a file's S_ISUID is cleared, S_ISGID too when the group may
// execute it.
type chownClears struct{ sys.OSFS }

func (chownClears) Lchown(path string, uid, gid int) error {
	info, err := os.Lstat(path)
	if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return err
	}
	mode := info.Mode() &^ os.ModeSetuid
	if mode&0o010 != 0 {
		mode &^= os.ModeSetgid
	}
	return os.Chmod(path, mode)
}

// The chmod of the ownership walk works on what the chown left: a setuid bit the chown cleared is never put back.
func TestRootTreeNeverPutsBackWhatChownCleared(t *testing.T) {
	w := newRuntimeWorld(t)
	dir := filepath.Join(w.root, "tree")
	writeTestFile(t, filepath.Join(dir, "f"), "x", 0o775)
	if err := os.Chmod(filepath.Join(dir, "f"), os.ModeSetuid|os.ModeSetgid|0o775); err != nil {
		t.Fatal(err)
	}
	w.r.S.FS = chownClears{}
	w.r.Box = apply.New(context.Background(), w.r.S, w.p, true)
	if !w.r.Box.Owners {
		t.Skip("ABOX_TEST is set in this environment")
	}
	if err := w.r.rootTree(dir); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(dir, "f")); info.Mode() != 0o755 {
		t.Errorf("%v", info.Mode())
	}
}

func TestTheInstalledBinaryIsNeverReinstalled(t *testing.T) {
	w := newRuntimeWorld(t)
	w.source()
	writeTestFile(t, filepath.Join(w.p.Bin, "abox"), "the installed binary", 0o755)
	w.r.Exe = filepath.Join(w.p.Bin, "abox")
	err := w.r.Binary()
	if err == nil || strings.ReplaceAll(err.Error(), w.root, "<ROOT>") != "the abox binary that runs is the installed <ROOT>/opt/abox/bin/abox, not this release's build. Build it with scripts/build.sh, or install from a release tree, then run the installer again" {
		t.Errorf("%v", err)
	}
}
