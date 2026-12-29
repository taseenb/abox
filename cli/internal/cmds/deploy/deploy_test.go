package deploy_test

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/cmds/deploy"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

const (
	ubuntu = "os=Linux\narch=x86_64\ninit=systemd\nuser=admin\nsudo=yes\ndistro=ubuntu\ndistro_version=24.04\ndistro_like=debian\n"
	sshTo  = "ssh -o ConnectTimeout=15 -o ServerAliveInterval=15 -o ServerAliveCountMax=3 "
	dir    = "/tmp/abox-src.Ab12Cd"
)

type world struct {
	h        *clitest.Harness
	reg      *cli.Registry
	client   *remote.Client
	cfg      string
	releases *systest.FakeReleases
	source   string
}

// elfFor: the header of a Linux executable for machine (62 amd64, 183 arm64).
func elfFor(machine byte) []byte {
	h := make([]byte, 64)
	copy(h, []byte{0x7f, 'E', 'L', 'F', 2, 1, 1})
	h[16], h[18], h[20], h[52], h[54], h[58] = 2, machine, 1, 64, 56, 64
	return h
}

// makeTree is a release's tree with its binary for an amd64 box; bareTree has none.
func makeTree(t *testing.T, version string) string {
	t.Helper()
	root := bareTree(t, version)
	if err := os.MkdirAll(filepath.Join(root, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dist", "abox_"+version+"_linux_amd64"), elfFor(62), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func bareTree(t *testing.T, version string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range map[string]string{"install.sh": "#!/bin/bash\n", "lib/install.sh": "#!/bin/bash\n", "bin/abox": "#!/bin/bash\n", "VERSION": version + "\n", "README.md": "r\n", "web/dist/index.html": "ui\n",
		"extensions/docker/extension.json": "{}\n", "extensions/hindsight/extension.json": "{}\n"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func newWorld(t *testing.T, boxes ...remote.Box) *world {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "USER": "t", "ABOX_SSH_MUX": "0"})
	registry, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range boxes {
		if err := registry.Add(b, nil); err != nil {
			t.Fatal(err)
		}
	}
	registry.ClearDefault() // these worlds test a box named by -b; the default box has its own tests (cmds/client, cli)
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
	w := &world{h: h, cfg: cfg, releases: &systest.FakeReleases{}, source: makeTree(t, "0.5.0")}
	h.Env.Releases = w.releases
	w.client = remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	client.Install(h.Env, w.client)
	w.reg = cli.NewRegistry()
	deploy.Register(w.reg, w.client)
	return w
}

func (w *world) vars(kv ...string) {
	old := w.h.Env.Getenv
	extra := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		extra[kv[i]] = kv[i+1]
	}
	w.h.Env.Getenv = func(k string) string {
		if v, ok := extra[k]; ok {
			return v
		}
		return old(k)
	}
}

func last(c sys.Cmd) string { return c.Args[len(c.Args)-1] }

func ssh(substr string) func(sys.Cmd) bool {
	return func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(last(c), substr) }
}

// sudo's probe: its script asks and exits, it runs nothing (a root command's script carries the same head and execs)
func isProbe(cmd string) bool {
	return strings.Contains(cmd, "exit 97") && !strings.Contains(cmd, "exec")
}

// probed answers sudo's probe before a terminal session: sudo needs no password there
func (w *world) probed() {
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && isProbe(last(c)) })
}

func label(c systest.FakeCall) string {
	cmd := last(c.Cmd)
	switch {
	case strings.Contains(cmd, "uname -s"):
		return "preflight"
	case strings.Contains(cmd, "mktemp -d"):
		return "stage"
	case strings.Contains(cmd, "rm -rf --"):
		return "cleanup"
	case isProbe(cmd):
		return "probe"
	case strings.Contains(cmd, "install.sh"):
		return "install"
	case strings.Contains(cmd, `sudo -S -p "" -v`):
		return "verify"
	case strings.Contains(cmd, "--dry-run"):
		return "upgrade --dry-run"
	case strings.Contains(cmd, "upgrade"):
		return "upgrade"
	case strings.HasSuffix(cmd, " --json"):
		return "read"
	}
	return "other:" + cmd
}

func (w *world) steps() string {
	var out []string
	for _, c := range w.h.Runner.Recorded() {
		out = append(out, label(c))
	}
	return strings.Join(out, ",")
}

func (w *world) call(name string) systest.FakeCall {
	for _, c := range w.h.Runner.Recorded() {
		if label(c) == name {
			return c
		}
	}
	return systest.FakeCall{}
}

func (w *world) boxIs(answer string) { w.h.Runner.OnCmd(ssh("uname -s")).Prints(answer) }
func (w *world) staged()             { w.h.Runner.OnCmd(ssh("mktemp -d")).Prints(dir + "\n") }
func (w *world) cleaned()            { w.h.Runner.OnCmd(ssh("rm -rf --")) }

func (w *world) registered(t *testing.T) []remote.Box {
	t.Helper()
	registry, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(w.cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	return registry.Boxes()
}

func (w *world) run(args ...string) int { return w.h.Run(w.reg, args...) }

func untar(t *testing.T, data string) map[string]string {
	t.Helper()
	gz, err := gzip.NewReader(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	files := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		files[h.Name] = string(b)
	}
}

func TestInstallRunsTheWholeFlowAndRegistersTheBox(t *testing.T) {
	w := newWorld(t)
	w.boxIs(ubuntu)
	w.staged()
	w.probed()
	w.h.Runner.OnCmd(ssh("install.sh")).Prints("installer output\n")
	w.cleaned()
	if code := w.run("install", "admin@my-box.example", "--source", w.source, "--repos", "a/b,c/d", "--ext", "docker", "--ext", "hindsight"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight,stage,probe,install,read,cleanup" {
		t.Fatalf("%s", got)
	}
	want := sshTo + "-o LogLevel=ERROR -t -- admin@my-box.example sudo bash " + dir + "/install.sh --admin-user admin --repos a/b,c/d --ext docker --ext hindsight"
	if got := w.call("install").Cmd.Describe(); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if len(w.h.Prompt.Questions) != 0 {
		t.Fatalf("the client asked %v: sudo and the installer ask on the box", w.h.Prompt.Questions)
	}
	files := untar(t, w.call("stage").Stdin.Text())
	if files["VERSION"] != "0.5.0\n" || files["lib/install.sh"] == "" {
		t.Fatalf("%v", files)
	}
	boxes := w.registered(t)
	if len(boxes) != 1 || boxes[0].Name != "my-box" || boxes[0].Dest != "admin@my-box.example" {
		t.Fatalf("%v", boxes)
	}
	out := w.h.Out.String()
	for _, s := range []string{"abox 0.5.0 is installed on my-box", "abox doctor", "abox web"} { // the first box is the default
		if !strings.Contains(out, s) {
			t.Errorf("%q is missing from %q", s, out)
		}
	}
	for _, step := range []string{"✓ Checked admin@my-box.example · ubuntu 24.04, amd64, systemd: no abox yet\n", "✓ Sent abox 0.5.0 ("} {
		if !strings.Contains(out, step) {
			t.Errorf("the step %q is missing from %q", step, out)
		}
	}
	if w.h.Err.String() != "" {
		t.Errorf("the steps are quiet: %q", w.h.Err.String())
	}
}

func TestInstallRefusesAMachineThatIsNotABoxBeforeSendingAnything(t *testing.T) {
	cases := map[string]struct{ answer, want string }{
		"macOS":      {"os=Darwin\narch=arm64\ninit=launchd\nuser=me\nsudo=yes\n", "macOS"},
		"alpine":     {"os=Linux\narch=x86_64\ninit=other\nuser=admin\nsudo=yes\ndistro=alpine\ndistro_version=3.20\n", "alpine"},
		"root login": {strings.Replace(ubuntu, "user=admin", "user=root", 1), "not as root"},
		"no sudo":    {strings.Replace(ubuntu, "sudo=yes", "sudo=no", 1), "sudo"},
		"installed":  {ubuntu + "abox=0.4.0\n", "already installed"},
	}
	for name, c := range cases {
		w := newWorld(t)
		w.boxIs(c.answer)
		if code := w.run("install", "admin@host.example", "--source", w.source); code != 1 || !strings.Contains(w.h.Err.String(), c.want) {
			t.Errorf("%s: exit %d: %s", name, code, w.h.Err.String())
		}
		if got := w.steps(); got != "preflight" {
			t.Errorf("%s: only the preflight may run, got %s", name, got)
		}
		if len(w.registered(t)) != 0 {
			t.Errorf("%s: nothing is registered", name)
		}
	}
	w := newWorld(t)
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.run("install", "admin@host.example", "--source", w.source)
	if !strings.Contains(w.h.Err.String(), "abox -b ") || !strings.Contains(w.h.Err.String(), "upgrade") {
		t.Errorf("%s", w.h.Err.String())
	}
}

func TestInstallChecksEverythingItCanBeforeContactingTheBox(t *testing.T) {
	other := remote.Box{Name: "my-box", Dest: "admin@elsewhere.example"}
	cases := map[string]struct {
		args  []string
		boxes []remote.Box
		want  string
	}{
		"no destination":                  {[]string{"install", "--source", "X"}, nil, "DESTINATION"},
		"two destinations":                {[]string{"install", "a@b", "c@d", "--source", "X"}, nil, "DESTINATION"},
		"a destination that is an option": {[]string{"install", "--source", "X", "--", "-oProxyCommand=evil"}, nil, "dash"},
		"no source":                       {[]string{"install", "admin@h.example"}, nil, "--source"},
		"two sources":                     {[]string{"install", "admin@h.example", "--source", "X", "--release", "0.5.0"}, nil, "not both"},
		"a bad version":                   {[]string{"install", "admin@h.example", "--release", "../x"}, nil, "not a release version"},
		"bad repos":                       {[]string{"install", "admin@h.example", "--source", "X", "--repos", "a/b;rm -rf /"}, nil, "--repos"},
		"repos without a slash":           {[]string{"install", "admin@h.example", "--source", "X", "--repos", "justname"}, nil, "--repos"},
		"a bad name":                      {[]string{"install", "admin@h.example", "--source", "X", "--name", "Bad Name"}, nil, "box name"},
		"a bad extension id":              {[]string{"install", "admin@h.example", "--source", "X", "--ext", "x;rm"}, nil, "not an extension id"},
		"a name that is a verb":           {[]string{"install", "admin@h.example", "--source", "X", "--name", "status"}, nil, "command"},
		"a name in use":                   {[]string{"install", "admin@new.example", "--source", "X", "--name", "my-box"}, []remote.Box{other}, "already registered"},
		"a secret on stdin":               {[]string{"install", "admin@h.example", "--source", "X", "--credential", "github_token=-"}, nil, "on the box"},
		"a credential with no path":       {[]string{"install", "admin@h.example", "--source", "X", "--credential", "github_token"}, nil, "NAME=VALUE"},
		"the gone secret file":            {[]string{"install", "admin@h.example", "--source", "X", "--secret-file", "/root/s"}, nil, "secret-file"},
		"the gone App id":                 {[]string{"install", "admin@h.example", "--source", "X", "--github-app-id", "42"}, nil, "github-app-id"},
		"an unusable name derived":        {[]string{"install", "admin@192.168.1.5", "--source", "X"}, []remote.Box{{Name: "host", Dest: "x@y"}}, "--name"},
		"a box":                           {[]string{"-b", "my-box", "install", "admin@h.example", "--source", "X"}, []remote.Box{other}, "does not take a box"},
	}
	for name, c := range cases {
		w := newWorld(t, c.boxes...)
		args := append([]string{}, c.args...)
		for i, a := range args {
			if a == "X" {
				args[i] = w.source
			}
		}
		if code := w.run(args...); code == 0 || !strings.Contains(w.h.Err.String(), c.want) {
			t.Errorf("%s: exit %d, want a message that says %q: %s", name, code, c.want, w.h.Err.String())
		}
		if len(w.h.Runner.Calls()) != 0 {
			t.Errorf("%s: the box was contacted: %v", name, w.h.Runner.Calls())
		}
	}
}

func TestInstallNeedsASourceItCanRead(t *testing.T) {
	w := newWorld(t)
	w.boxIs(ubuntu)
	if code := w.run("install", "admin@h.example", "--source", filepath.Join(t.TempDir(), "absent")); code != 1 || !strings.Contains(w.h.Err.String(), "absent") {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight" {
		t.Fatalf("a source that cannot be read stops the flow before anything is sent: %s", got)
	}
}

func TestAFailedInstallerIsNotRegisteredAndItsDirectoryIsRemoved(t *testing.T) {
	w := newWorld(t)
	w.boxIs(ubuntu)
	w.staged()
	w.probed()
	w.h.Runner.OnCmd(ssh("install.sh")).Exits(1)
	w.cleaned()
	if code := w.run("install", "admin@my-box.example", "--source", w.source); code != 1 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight,stage,probe,install,cleanup" {
		t.Fatalf("%s", got)
	}
	if len(w.registered(t)) != 0 {
		t.Fatal("a box whose install failed is not registered")
	}
	if !strings.Contains(w.h.Err.String(), "run the same command again") {
		t.Fatalf("%s", w.h.Err.String())
	}
}

func TestAnInterruptedInstallerLeavesItsDirectoryAndSaysSo(t *testing.T) {
	for name, rule := range map[string]func(*systest.FakeRule){
		"Ctrl-C":              func(r *systest.FakeRule) { r.Fails(context.Canceled) },
		"the connection lost": func(r *systest.FakeRule) { r.Exits(255) },
		"a hangup":            func(r *systest.FakeRule) { r.Killed("hangup") },
	} {
		w := newWorld(t)
		w.boxIs(ubuntu)
		w.staged()
		w.probed()
		rule(w.h.Runner.OnCmd(ssh("install.sh")))
		w.cleaned()
		if code := w.run("install", "admin@my-box.example", "--source", w.source); code == 0 {
			t.Fatalf("%s: exit 0", name)
		}
		if got := w.steps(); got != "preflight,stage,probe,install" {
			t.Errorf("%s: no cleanup after an installer that may still run: %s", name, got)
		}
		if msg := w.h.Err.String(); !strings.Contains(msg, dir) || !strings.Contains(msg, "may still be running") {
			t.Errorf("%s: %s", name, msg)
		}
		if len(w.registered(t)) != 0 {
			t.Errorf("%s: registered", name)
		}
	}
}

func TestAStreamThatFailsStopsTheFlow(t *testing.T) {
	w := newWorld(t)
	w.boxIs(ubuntu)
	w.h.Runner.OnCmd(ssh("mktemp -d")).Exits(255).Complains("client_loop: send disconnect: Broken pipe\n")
	if code := w.run("install", "admin@my-box.example", "--source", w.source); code == 0 {
		t.Fatal("exit 0")
	}
	if got := w.steps(); got != "preflight,stage" {
		t.Fatalf("%s", got)
	}
}

func TestAChangedHostKeyIsExplainedAndNothingElseHappens(t *testing.T) {
	w := newWorld(t)
	w.h.Runner.OnCmd(ssh("uname -s")).Exits(255).Complains("WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!\nHost key verification failed.\n")
	if code := w.run("install", "admin@my-box.example", "--source", w.source); code == 0 || !strings.Contains(w.h.Err.String(), "ssh-keygen -R my-box.example") {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight" {
		t.Fatalf("%s", got)
	}
}

func TestInstallNonInteractiveIsTheScriptedForm(t *testing.T) {
	w := newWorld(t)
	w.boxIs(ubuntu)
	w.staged()
	w.h.Runner.OnCmd(ssh("install.sh")).Prints("done\n")
	w.cleaned()
	if code := w.run("install", "admin@my-box.example", "--source", w.source, "--non-interactive", "--credential", "github_token=/root/abox-secrets"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	cmd := w.call("install").Cmd
	if contains(cmd.Args, "-t") || !contains(cmd.Args, "-T") {
		t.Fatalf("no terminal for a scripted install: %v", cmd.Args)
	}
	got := last(cmd)
	if !strings.Contains(got, `exec sudo -n "$@"`) || !strings.HasSuffix(got, " sh bash "+dir+"/install.sh --admin-user admin --non-interactive --credential github_token=/root/abox-secrets") {
		t.Fatalf("%s", got)
	}
	if len(w.registered(t)) != 1 {
		t.Fatal("registered after success")
	}
}

func TestInstallFromARelease(t *testing.T) {
	w := newWorld(t)
	tree, err := remote.PackSource(context.Background(), w.h.Env.Session, makeTree(t, "0.5.0"), remote.ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(tree.Data)
	base, bin := "https://github.com/taseenb/abox/releases/download/v0.5.0/", sha256.Sum256(elfFor(62))
	w.releases.Files = map[string][]byte{
		base + "SHA256SUMS":             []byte(hex.EncodeToString(sum[:]) + "  abox-0.5.0-tree.tar.gz\n" + hex.EncodeToString(bin[:]) + "  abox_0.5.0_linux_amd64\n"),
		base + "abox-0.5.0-tree.tar.gz": tree.Data,
	}
	w.boxIs(ubuntu)
	w.staged()
	w.h.Runner.OnCmd(ssh("install.sh"))
	w.cleaned()
	if code := w.run("install", "admin@my-box.example", "--release", "v0.5.0"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if w.call("stage").Stdin.Text() != string(tree.Data) {
		t.Fatal("the box gets the release's tree byte for byte")
	}
	if !strings.Contains(w.h.Out.String(), "✓ Downloaded abox v0.5.0 · checked against its SHA256SUMS\n") {
		t.Fatalf("%s", w.h.Out.String())
	}
	w = newWorld(t)
	w.releases.Files = map[string][]byte{base + "SHA256SUMS": []byte(strings.Repeat("0", 64) + "  abox-0.5.0-tree.tar.gz\n"), base + "abox-0.5.0-tree.tar.gz": tree.Data}
	w.boxIs(ubuntu)
	if code := w.run("install", "admin@my-box.example", "--release", "0.5.0"); code != 1 || !strings.Contains(w.h.Err.String(), "does not match SHA256SUMS") {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight" {
		t.Fatalf("%s", got)
	}
}

// With neither --release nor --source, an install takes the release this client is; a build that is none must be told.
func TestInstallTakesTheClientsOwnRelease(t *testing.T) {
	old := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = old })
	w := newWorld(t)
	w.releaseTree(t, true)
	buildinfo.Version = "0.44.1"
	w.boxIs(ubuntu)
	w.staged()
	w.h.Runner.OnCmd(ssh("install.sh"))
	w.cleaned()
	if code := w.run("install", "admin@my-box.example"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if !strings.Contains(w.h.Out.String(), "✓ Downloaded abox v0.44.1 · checked against its SHA256SUMS\n") {
		t.Fatalf("%s", w.h.Out.String())
	}
	buildinfo.Version = "0.44.1-dev"
	w = newWorld(t)
	if code := w.run("install", "admin@my-box.example"); code != 2 || !strings.Contains(w.h.Err.String(), "--release VERSION") || w.steps() != "" {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
}

func TestInstallOnADestinationThatIsAlreadyRegisteredUsesThatBox(t *testing.T) {
	w := newWorld(t, remote.Box{Name: "prod", Dest: "admin@my-box.example"})
	w.boxIs(ubuntu)
	w.staged()
	w.h.Runner.OnCmd(ssh("install.sh"))
	w.cleaned()
	if code := w.run("install", "ssh://admin@my-box.example", "--source", w.source); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if boxes := w.registered(t); len(boxes) != 1 || boxes[0].Name != "prod" {
		t.Fatalf("no second registration: %v", boxes)
	}
	if !strings.Contains(w.h.Out.String(), "abox -b prod doctor") {
		t.Fatalf("%s", w.h.Out.String())
	}
}

func TestAStagingDirectoryThatCannotBeRemovedOnlyWarns(t *testing.T) {
	w := newWorld(t)
	w.boxIs(ubuntu)
	w.staged()
	w.h.Runner.OnCmd(ssh("install.sh"))
	w.h.Runner.OnCmd(ssh("rm -rf --")).Exits(1).Complains("rm: cannot remove\n")
	if code := w.run("install", "admin@my-box.example", "--source", w.source); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if msg := w.h.Err.String(); !strings.Contains(msg, "could not remove "+dir) {
		t.Fatalf("%s", msg)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var myBox = remote.Box{Name: "my-box", Dest: "admin@my-box.example"}

func (w *world) upgradeRules(password bool) {
	r := w.h.Runner
	if password {
		r.OnCmd(ssh(`exec sudo -n abox`)).Exits(97).Once()
		r.OnCmd(ssh(`sudo -S -p "" -v`))
		r.OnCmd(func(c sys.Cmd) bool {
			return c.Name == "ssh" && strings.Contains(last(c), `sudo -n -- abox`) && strings.Contains(last(c), "--dry-run")
		}).Prints("upgrade plan\n  from: abox 0.4.0\n  to:   abox 0.5.0\n")
		r.OnCmd(ssh(`sudo -n -- abox`)).Prints("upgrade done\nNext: sudo abox doctor\n")
		return
	}
	r.OnCmd(func(c sys.Cmd) bool {
		return c.Name == "ssh" && strings.Contains(last(c), `exec sudo -n abox`) && strings.Contains(last(c), "--dry-run")
	}).Prints("upgrade plan\n")
	r.OnCmd(ssh(`exec sudo -n abox`)).Prints("upgrade done\nNext: sudo abox doctor\n")
}

func TestUpgradeStreamsPlansConfirmsAndRuns(t *testing.T) {
	w := newWorld(t, myBox)
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.staged()
	w.upgradeRules(true)
	w.cleaned()
	w.h.Prompt.Answers = []string{"pw", "y"}
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight,stage,upgrade --dry-run,verify,upgrade --dry-run,upgrade,cleanup" {
		t.Fatalf("%s", got)
	}
	qs := w.h.Prompt.Questions
	if len(qs) != 2 || !strings.HasPrefix(qs[0], "[sudo] password for admin@my-box.example") || !strings.Contains(qs[1], "my-box") || !strings.Contains(qs[1], "0.4.0") || !strings.Contains(qs[1], "0.5.0") {
		t.Fatalf("one password, one confirmation that names the versions: %q", qs)
	}
	calls := w.h.Runner.Recorded()
	for _, c := range calls {
		if label(c) == "upgrade" && !strings.HasSuffix(last(c.Cmd), " sh upgrade --source "+dir) {
			t.Fatalf("%s", last(c.Cmd))
		}
	}
	out := w.h.Out.String()
	if !strings.Contains(out, "upgrade plan") || !strings.Contains(out, "upgrade done") || !strings.Contains(out, "abox -b my-box doctor") {
		t.Fatalf("the box's own plan and result are shown: %q", out)
	}
	if strings.Contains(out+w.h.Err.String(), "\npw") {
		t.Fatal("the password was printed")
	}
}

func TestUpgradeDryRunStopsAfterThePlan(t *testing.T) {
	w := newWorld(t, myBox)
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.staged()
	w.upgradeRules(false)
	w.cleaned()
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source, "--dry-run"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight,stage,upgrade --dry-run,cleanup" {
		t.Fatalf("%s", got)
	}
	if len(w.h.Prompt.Questions) != 0 || !strings.Contains(w.h.Out.String(), "nothing was changed") {
		t.Fatalf("%v %q", w.h.Prompt.Questions, w.h.Out.String())
	}
}

func TestDecliningTheUpgradeChangesNothing(t *testing.T) {
	for _, answer := range []string{"n", "N", "", "no", "yes please no", "maybe"} {
		w := newWorld(t, myBox)
		w.boxIs(ubuntu + "abox=0.4.0\n")
		w.staged()
		w.upgradeRules(false)
		w.cleaned()
		w.h.Prompt.Answers = []string{answer}
		code := w.run("-b", "my-box", "upgrade", "--source", w.source)
		if code != 1 || !strings.Contains(w.h.Err.String(), "not upgraded") {
			t.Errorf("%q: exit %d: %s", answer, code, w.h.Err.String())
		}
		if got := w.steps(); got != "preflight,stage,upgrade --dry-run,cleanup" {
			t.Errorf("%q: %s", answer, got)
		}
	}
	for _, answer := range []string{"y", "Y", "yes", "YES", " y "} {
		w := newWorld(t, myBox)
		w.boxIs(ubuntu + "abox=0.4.0\n")
		w.staged()
		w.upgradeRules(false)
		w.cleaned()
		w.h.Prompt.Answers = []string{answer}
		if code := w.run("-b", "my-box", "upgrade", "--source", w.source); code != 0 {
			t.Errorf("%q: exit %d: %s", answer, code, w.h.Err.String())
		}
	}
}

func TestUpgradeYesSkipsTheQuestion(t *testing.T) {
	w := newWorld(t, myBox)
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.staged()
	w.upgradeRules(false)
	w.cleaned()
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source, "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if len(w.h.Prompt.Questions) != 0 || w.steps() != "preflight,stage,upgrade --dry-run,upgrade,cleanup" {
		t.Fatalf("%v %s", w.h.Prompt.Questions, w.steps())
	}
}

func TestUpgradeWithoutAWayToConfirmSaysSoBeforeContactingTheBox(t *testing.T) {
	w := newWorld(t, myBox)
	w.vars("ABOX_NON_INTERACTIVE", "1")
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source); code != 1 || !strings.Contains(w.h.Err.String(), "--yes") {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if len(w.h.Runner.Calls()) != 0 {
		t.Fatalf("nothing is sent when it cannot be confirmed: %v", w.h.Runner.Calls())
	}
	w = newWorld(t, myBox)
	w.vars("ABOX_NON_INTERACTIVE", "1")
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.staged()
	w.upgradeRules(false)
	w.cleaned()
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source, "--dry-run"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	w = newWorld(t, myBox)
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.staged()
	w.upgradeRules(false)
	w.cleaned()
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source); code != 1 || !strings.Contains(w.h.Err.String(), "--yes") {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight,stage,upgrade --dry-run,cleanup" {
		t.Fatalf("%s", got)
	}
}

func TestCtrlCAtTheConfirmationEndsSilentlyAndCleansUp(t *testing.T) {
	w := newWorld(t, myBox)
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.staged()
	w.upgradeRules(false)
	w.cleaned()
	w.h.Prompt.Fail = sys.ErrInterrupted
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source); code != 130 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight,stage,upgrade --dry-run,cleanup" {
		t.Fatalf("%s", got)
	}
}

func TestUpgradeRefusesABoxThatHasNoAbox(t *testing.T) {
	w := newWorld(t, myBox)
	w.boxIs(ubuntu)
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source); code != 1 || !strings.Contains(w.h.Err.String(), "abox install admin@my-box.example") {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight" {
		t.Fatalf("%s", got)
	}
}

func TestUpgradeRefusesAMachineThatCannotBeABox(t *testing.T) {
	w := newWorld(t, myBox)
	w.boxIs("os=Darwin\narch=arm64\ninit=launchd\nuser=me\nsudo=yes\nabox=0.4.0\n")
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source); code != 1 || !strings.Contains(w.h.Err.String(), "macOS") {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	w = newWorld(t, myBox)
	w.boxIs(strings.Replace(ubuntu, "sudo=yes", "sudo=no", 1) + "abox=0.4.0\n")
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source); code != 1 || !strings.Contains(w.h.Err.String(), "sudo") {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
}

func TestAFailedUpgradeKeepsItsExitCodeAndRemovesItsDirectory(t *testing.T) {
	w := newWorld(t, myBox)
	w.source = makeTree(t, "0.22.0") // the binary it sends is a detail of this machine's
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.staged()
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(last(c), "--dry-run") }).Prints("upgrade plan\n")
	w.h.Runner.OnCmd(ssh(`exec sudo -n abox`)).Exits(1).Complains("abox: the upgrade failed. abox is rolling back to the snapshot\n")
	w.cleaned()
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source, "--yes"); code != 1 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight,stage,upgrade --dry-run,upgrade,cleanup" {
		t.Fatalf("%s", got)
	}
	if !strings.Contains(w.h.Err.String(), "rolling back") {
		t.Fatalf("the box's own words are shown: %s", w.h.Err.String())
	}
	// the box said its failure: what this machine held of sending the release does not follow it
	if strings.Contains(w.h.Err.String(), "Details:") {
		t.Errorf("this machine's details follow the box's failure: %s", w.h.Err.String())
	}
}

func TestAnInterruptedUpgradeLeavesItsDirectoryAndSaysSo(t *testing.T) {
	for name, rule := range map[string]func(*systest.FakeRule){
		"Ctrl-C":     func(r *systest.FakeRule) { r.Fails(context.Canceled) },
		"connection": func(r *systest.FakeRule) { r.Exits(255) },
	} {
		w := newWorld(t, myBox)
		w.boxIs(ubuntu + "abox=0.4.0\n")
		w.staged()
		w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(last(c), "--dry-run") }).Prints("plan\n")
		rule(w.h.Runner.OnCmd(ssh(`exec sudo -n abox`)))
		w.cleaned()
		if code := w.run("-b", "my-box", "upgrade", "--source", w.source, "--yes"); code == 0 {
			t.Fatalf("%s: exit 0", name)
		}
		if got := w.steps(); got != "preflight,stage,upgrade --dry-run,upgrade" {
			t.Errorf("%s: %s", name, got)
		}
		if msg := w.h.Err.String(); !strings.Contains(msg, dir) || !strings.Contains(msg, "may still be running") || !strings.Contains(msg, "abox -b my-box") {
			t.Errorf("%s: %s", name, msg)
		}
	}
}

func TestAFailedDryRunStopsBeforeAnythingIsChanged(t *testing.T) {
	w := newWorld(t, myBox)
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.staged()
	w.h.Runner.OnCmd(ssh(`exec sudo -n abox`)).Exits(1).Complains("abox: the new release's preflight failed. Nothing was changed.\n")
	w.cleaned()
	w.h.Prompt.Answers = []string{"y"}
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source); code != 1 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight,stage,upgrade --dry-run,cleanup" || len(w.h.Prompt.Questions) != 0 {
		t.Fatalf("%s %v", got, w.h.Prompt.Questions)
	}
}

func TestUpgradeFromARelease(t *testing.T) {
	w := newWorld(t, myBox)
	tree, err := remote.PackSource(context.Background(), w.h.Env.Session, makeTree(t, "0.5.0"), remote.ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(tree.Data)
	base, bin := "https://github.com/taseenb/abox/releases/download/v0.5.0/", sha256.Sum256(elfFor(62))
	w.releases.Files = map[string][]byte{
		base + "SHA256SUMS":             []byte(hex.EncodeToString(sum[:]) + "  abox-0.5.0-tree.tar.gz\n" + hex.EncodeToString(bin[:]) + "  abox_0.5.0_linux_amd64\n"),
		base + "abox-0.5.0-tree.tar.gz": tree.Data,
	}
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.staged()
	w.upgradeRules(false)
	w.cleaned()
	if code := w.run("-b", "my-box", "upgrade", "--release", "0.5.0", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if w.call("stage").Stdin.Text() != string(tree.Data) {
		t.Fatal("the release's tree, byte for byte")
	}
}

func TestUpgradeChecksItsArgumentsBeforeContactingTheBox(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no source":   {[]string{"-b", "my-box", "upgrade"}, "--source"},
		"two sources": {[]string{"-b", "my-box", "upgrade", "--source", "X", "--release", "0.5.0"}, "not both"},
		"bad version": {[]string{"-b", "my-box", "upgrade", "--release", "latest", "--yes"}, "not a release version"},
		"no box":      {[]string{"upgrade", "--source", "X"}, "needs a box"},
		"an argument": {[]string{"-b", "my-box", "upgrade", "--source", "X", "now"}, "no arguments"},
		"unknown box": {[]string{"-b", "nope", "upgrade", "--source", "X"}, "nope"},
	} {
		w := newWorld(t, myBox)
		args := append([]string{}, c.args...)
		for i, a := range args {
			if a == "X" {
				args[i] = w.source
			}
		}
		if code := w.run(args...); code == 0 || !strings.Contains(w.h.Err.String(), c.want) {
			t.Errorf("%s: exit %d, want %q: %s", name, code, c.want, w.h.Err.String())
		}
		if len(w.h.Runner.Calls()) != 0 {
			t.Errorf("%s: the box was contacted: %v", name, w.h.Runner.Calls())
		}
	}
}

func TestTheDefaultNameOfABox(t *testing.T) {
	for dest, want := range map[string]string{
		"admin@my-box.example":     "my-box",
		"admin@My-Box.Example.COM": "my-box",
		"prod":                     "prod",
		"admin@192.168.1.5":        "host",
		"admin@[::1]":              "host",
		"admin@my_box.example.com": "my-box",
		"admin@-x.example.com":     "x",
		"admin@" + strings.Repeat("a", 40) + ".example.com": strings.Repeat("a", 32),
		"admin@box.example.com":                             "host", // "box" is a command: a box cannot be called that
		"admin@status.example.com":                          "host",
	} {
		w := newWorld(t)
		w.boxIs(ubuntu)
		w.staged()
		w.h.Runner.OnCmd(ssh("install.sh"))
		w.cleaned()
		if code := w.run("install", dest, "--source", w.source); code != 0 {
			t.Errorf("%s: exit %d: %s", dest, code, w.h.Err.String())
			continue
		}
		if boxes := w.registered(t); len(boxes) != 1 || boxes[0].Name != want {
			t.Errorf("%s: registered %v, want the name %q", dest, boxes, want)
		}
	}
}

func TestAnInstallerThatNeverStartedIsCleanedUpAndExplained(t *testing.T) {
	for name, diag := range map[string]string{
		"refused":    "ssh: connect to host my-box.example port 22: Connection refused\n",
		"a bad key":  "admin@my-box.example: Permission denied (publickey).\n",
		"a host key": "WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!\nHost key verification failed.\n",
	} {
		w := newWorld(t)
		w.boxIs(ubuntu)
		w.staged()
		w.h.Runner.OnCmd(ssh("install.sh")).Exits(255).Complains(diag)
		w.cleaned()
		if code := w.run("install", "admin@my-box.example", "--source", w.source, "--non-interactive"); code == 0 {
			t.Fatalf("%s: exit 0", name)
		}
		if got := w.steps(); got != "preflight,stage,install,cleanup" {
			t.Errorf("%s: the directory is removed when nothing ran: %s", name, got)
		}
		if msg := w.h.Err.String(); strings.Contains(msg, "may still be running") || !strings.Contains(msg, "could not reach") && !strings.Contains(msg, "check the user and the key") {
			t.Errorf("%s: %s", name, msg)
		}
	}
	w := newWorld(t, myBox)
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.staged()
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(last(c), "--dry-run") }).Prints("plan\n")
	w.h.Runner.OnCmd(ssh(`exec sudo -n abox`)).Exits(255).Complains("ssh: connect to host my-box.example port 22: Connection refused\n")
	w.cleaned()
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source, "--yes"); code == 0 {
		t.Fatal("exit 0")
	}
	if got := w.steps(); got != "preflight,stage,upgrade --dry-run,upgrade,cleanup" {
		t.Errorf("an upgrade that never started leaves nothing on the box: %s", got)
	}
}

func TestAnInstalledBoxIsPointedAtTheExactUpgradeCommand(t *testing.T) {
	w := newWorld(t, remote.Box{Name: "vm", Dest: "vm"})
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.run("install", "vm", "--release", "0.5.0")
	if msg := w.h.Err.String(); !strings.Contains(msg, "abox -b vm upgrade --release 0.5.0") || strings.Contains(msg, "abox add") {
		t.Fatalf("a registered box: %s", msg)
	}
	w = newWorld(t)
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.run("install", "admin@my-box.example", "--source", w.source)
	if msg := w.h.Err.String(); !strings.Contains(msg, "abox add my-box admin@my-box.example") || !strings.Contains(msg, "abox -b my-box upgrade --source "+w.source) {
		t.Fatalf("a box not registered yet: %s", msg)
	}
	if len(w.registered(t)) != 0 {
		t.Fatal("a refused install registers nothing")
	}
}

// `sudo abox install --source DIR` on a box hands over to `bash DIR/install.sh`.
func TestOnABoxTheLocalInstallIsTheTreesOwnInstaller(t *testing.T) {
	w := newWorld(t, remote.Box{Name: "prod", Dest: "admin@prod.example"})
	root := t.TempDir()
	for path, mode := range map[string]os.FileMode{filepath.Join(root, "etc/abox/instance.json"): 0o644, filepath.Join(root, "opt/abox/bin/abox"): 0o755,
		filepath.Join(w.source, "install.sh"): 0o755} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); err != nil {
			if err := os.WriteFile(path, []byte("{}"), mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	w.vars("ABOX_ROOT", root)
	// the tree's real path, the one the trust check returns (macOS's /var is a link)
	installer, _ := filepath.EvalSymlinks(filepath.Join(w.source, "install.sh"))
	handedTo := func(args []string, want string) {
		t.Helper()
		before := len(w.h.Exec.Calls())
		if code := w.h.Run(w.reg, args...); code != 0 {
			t.Fatalf("%v: code %d, stderr %q", args, code, w.h.Err.String())
		}
		calls := w.h.Exec.Calls()
		if len(calls) != before+1 || strings.Join(calls[before], " ") != want {
			t.Fatalf("%v: exec %q, want %q", args, calls[before:], want)
		}
	}
	handedTo([]string{"install", "--source", w.source, "--admin-user", "tester", "--check"}, "bash "+installer+" --admin-user tester --check")
	handedTo([]string{"install", "--source", w.source, "--admin-user", "tester", "--model", "p/m", "--small-model", "p/s", "--log", "/tmp/l",
		"--repos", "a/b", "--credential", "github_token=-"}, "bash "+installer+" --admin-user tester --model p/m --small-model p/s --log /tmp/l --repos a/b --credential github_token=-")
	handedTo([]string{"install", "--non-interactive", "--source", w.source, "--verbose"}, "bash "+installer+" --non-interactive --verbose")
	handedTo([]string{"install", "--source", w.source, "--option", "github.auth=app", "--credential", "github_app_key=/root/k.pem"},
		"bash "+installer+" --option github.auth=app --credential github_app_key=/root/k.pem")
	for args, want := range map[string]string{
		"install --check":                       "abox: abox install requires --source DIR (a checkout or unpacked release); ./install.sh passes its own directory\n",
		"install --source /nonexistent --check": "abox: source directory not found: /nonexistent\n",
		"install --source " + root + " --check": "abox: no installer at " + root + "/install.sh (is " + root + " an abox checkout?)\n",
	} {
		w.h.Err.Reset()
		before := len(w.h.Exec.Calls())
		if code := w.h.Run(w.reg, strings.Fields(args)...); code != 1 || w.h.Err.String() != want || len(w.h.Exec.Calls()) != before {
			t.Errorf("%s: %d %q", args, code, w.h.Err.String())
		}
	}
	before := len(w.h.Exec.Calls())
	w.h.Runner.On("ssh").Exits(255).Complains("ssh: connect to host x port 22: Connection refused\n")
	for _, args := range [][]string{
		{"install", "admin@new.example", "--source", w.source},
		{"install", "--source", w.source, "admin@new.example"},
		{"install", "--repos", "a/b", "--name", "new", "--source=" + w.source, "admin@new.example"},
		{"install", "-release", "0.5.1", "--non-interactive", "--credential", "github_token=/root/creds", "admin@new.example"},
		{"install", "--option", "github.auth=app", "--credential", "github_app_key=/root/k.pem", "--source", w.source, "admin@new.example"},
		{"install", "--source", w.source, "--", "admin@new.example"},
		{"-b", "prod", "upgrade", "--source", w.source},
		{"install", "--help"},
	} {
		w.h.Run(w.reg, args...)
		if calls := w.h.Exec.Calls(); len(calls) != before {
			t.Fatalf("%v: a client form was handed over: %q", args, calls[before:])
		}
	}
}

func TestABoxWithoutItsManifestIsStillABox(t *testing.T) {
	w := newWorld(t)
	root := t.TempDir()
	for _, path := range []string{filepath.Join(root, "opt/abox/bin/abox"), filepath.Join(w.source, "install.sh")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); err != nil {
			if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	w.vars("ABOX_ROOT", root)
	installer, _ := filepath.EvalSymlinks(filepath.Join(w.source, "install.sh"))
	if code := w.h.Run(w.reg, "install", "--source", w.source, "--admin-user", "tester"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, w.h.Err.String())
	}
	if calls := w.h.Exec.Calls(); len(calls) != 1 || strings.Join(calls[0], " ") != "bash "+installer+" --admin-user tester" {
		t.Fatalf("exec %q", calls)
	}
}

func TestATreeCarriesTheBinaryForTheBoxsArchitecture(t *testing.T) {
	arm := strings.Replace(ubuntu, "arch=x86_64", "arch=aarch64", 1)

	w := newWorld(t, myBox)
	w.source = bareTree(t, "0.5.1")
	w.boxIs(arm + "abox=0.5.0\n")
	code := w.run("-b", "my-box", "upgrade", "--source", w.source, "--dry-run")
	if code != 1 || !strings.Contains(w.h.Err.String(), "has no abox binary for the box (linux/arm64)") {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight" {
		t.Fatalf("something was sent: %s", got)
	}

	w = newWorld(t, myBox)
	w.source = bareTree(t, "0.5.1")
	if err := os.MkdirAll(filepath.Join(w.source, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.source, "dist", "abox_0.5.1_linux_arm64"), elfFor(183), 0o755); err != nil {
		t.Fatal(err)
	}
	w.boxIs(arm + "abox=0.5.0\n")
	w.staged()
	w.upgradeRules(false)
	w.cleaned()
	if code := w.run("-v", "-b", "my-box", "upgrade", "--source", w.source, "--dry-run"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if !strings.Contains(w.h.Out.String(), "the box's abox binary (linux/arm64): dist/abox_0.5.1_linux_arm64") { // a detail
		t.Fatalf("%s", w.h.Out.String())
	}
	staged := w.call("stage")
	gz, err := gzip.NewReader(strings.NewReader(staged.Stdin.Text()))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	found := false
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == "dist/abox_0.5.1_linux_arm64" {
			body, _ := io.ReadAll(tr)
			found = string(body) == string(elfFor(183)) && h.Mode == 0o755
		}
	}
	if !found {
		t.Fatal("the staged tree does not carry the box's binary")
	}
}

// On a box `sudo abox upgrade --source DIR` is the box's own; client flags and no --source are usage errors.
func TestOnABoxUpgradeIsTheBoxsOwnAndHandsOver(t *testing.T) {
	w := newWorld(t, remote.Box{Name: "prod", Dest: "admin@prod.example"})
	root := t.TempDir()
	for path, body := range map[string]string{
		filepath.Join(root, "etc/abox/instance.json"):   "{}",
		filepath.Join(root, "opt/abox/legacy/bin/abox"): "#!/bin/sh\n",
		filepath.Join(w.source, "lib/upgrade.sh"):       "# the hand-over contract\nUPGRADE_API=1\n",
		filepath.Join(w.source, "VERSION"):              "0.44.0\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w.vars("ABOX_ROOT", root)
	w.vars("ABOX_TEST", "1")
	for _, dry := range []bool{true, false} {
		args := []string{"upgrade", "--source", w.source}
		if dry {
			args = append(args, "--dry-run")
		}
		before := len(w.h.Exec.Calls())
		if code := w.h.Run(w.reg, args...); code != 0 {
			t.Fatalf("%v: code %d, stderr %q", args, code, w.h.Err.String())
		}
		calls, envs := w.h.Exec.Calls(), w.h.Exec.Envs()
		real, _ := filepath.EvalSymlinks(w.source)
		want := "bash " + filepath.Join(real, "bin/abox") + " upgrade --source " + real
		if dry {
			want += " --dry-run"
		}
		if len(calls) != before+1 || strings.Join(calls[before], " ") != want {
			t.Fatalf("%v: exec %q, want %q", args, calls[before:], want)
		}
		if strings.Join(envs[before], " ") != "ABOX_UPGRADE_HANDOVER=1" {
			t.Errorf("%v: the hand-over's environment %q", args, envs[before])
		}
	}
	if strings.Contains(w.h.Out.String()+w.h.Err.String(), "handing over") { // a detail, shown with -v
		t.Errorf("the hand-over is said without -v: %q", w.h.Out.String())
	}
	for _, args := range [][]string{{"upgrade"}, {"upgrade", "--source", w.source, "--release", "0.5.8"}, {"upgrade", "--source", w.source, "--yes"}} {
		before := len(w.h.Exec.Calls())
		if code := w.h.Run(w.reg, args...); code != 2 {
			t.Errorf("%v: code %d, want a usage error", args, code)
		}
		if len(w.h.Exec.Calls()) != before {
			t.Errorf("%v: handed over", args)
		}
	}
}

// The bootstrap's install: a positional is unknown and another --source is refused, never installed.
func TestTheBootstrapsInstallIsTheBoxsInstaller(t *testing.T) {
	tree, other := t.TempDir(), t.TempDir()
	for _, c := range []struct {
		args    []string
		code    int
		out     string
		errText string
	}{
		{[]string{"install", "--source", tree, "--help"}, 0, "usage: sudo ./install.sh [options]\n", ""},
		{[]string{"install", "--source", tree, "user@host"}, 1, "", "abox: unknown argument: user@host (try --help)\n"},
		{[]string{"install", "--source", tree, "--source", other, "--check"}, 1, "",
			"abox: this installer belongs to the tree " + tree + ". Install " + other + " with its own installer: sudo " + other + "/install.sh\n"},
		{[]string{"install", "--source", filepath.Join(tree, "none"), "--check"}, 1, "", "abox: --source " + filepath.Join(tree, "none") + " is not a directory\n"},
	} {
		w := newWorld(t)
		// the bootstrap's own build (its pid is this process's): every refusal removes it too
		build := filepath.Join(t.TempDir(), "abox-binary.x", "abox_0.5.9_linux_amd64")
		if err := os.MkdirAll(filepath.Dir(build), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(build, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
		base := w.h.Env.Getenv
		w.h.Env.Getenv = func(k string) string {
			switch k {
			case "ABOX_INSTALL_BOX":
				return "1"
			case "ABOX_SRC":
				return tree
			case "ABOX_BINARY_BUILT":
				return build
			case "ABOX_BINARY_BUILT_PID":
				return strconv.Itoa(os.Getpid())
			}
			return base(k)
		}
		code := w.run(c.args...)
		if code != c.code || !strings.HasPrefix(w.h.Out.String(), c.out) || w.h.Err.String() != c.errText {
			t.Errorf("%v: %d %q %q", c.args, code, w.h.Out.String(), w.h.Err.String())
		}
		if _, err := os.Stat(filepath.Dir(build)); err == nil {
			t.Errorf("%v: the bootstrap's build is still there", c.args)
		}
	}
}

func TestTheLocalInstallRefusesAnUntrustedTree(t *testing.T) {
	w := newWorld(t)
	root := t.TempDir()
	for _, path := range []string{filepath.Join(root, "opt/abox/bin/abox"), filepath.Join(w.source, "install.sh")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); err != nil {
			if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.Chmod(filepath.Join(w.source, "install.sh"), 0o757); err != nil {
		t.Fatal(err)
	}
	w.vars("ABOX_ROOT", root)
	if code := w.h.Run(w.reg, "install", "--source", w.source, "--check"); code != 1 || !strings.Contains(w.h.Err.String(), "is writable by others") || len(w.h.Exec.Calls()) != 0 {
		t.Fatalf("code %d, stderr %q, exec %q", code, w.h.Err.String(), w.h.Exec.Calls())
	}
}

func TestASignalEndsTheInstallerWith130(t *testing.T) {
	tree := t.TempDir()
	w := newWorld(t)
	base := w.h.Env.Getenv
	w.h.Env.Getenv = func(k string) string {
		switch k {
		case "ABOX_INSTALL_BOX", "ABOX_TEST":
			return "1"
		case "ABOX_SRC":
			return tree
		}
		return base(k)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if code := w.h.RunContext(ctx, w.reg, "install", "--source", tree, "--admin-user", "tester", "--check"); code != 130 || len(w.h.Runner.Calls()) != 0 {
		t.Fatalf("code %d, calls %q, stderr %q", code, w.h.Runner.Calls(), w.h.Err.String())
	}
}

func TestTheTreesBinAboxInstallsOnAFreshHost(t *testing.T) {
	w := newWorld(t)
	if err := os.WriteFile(filepath.Join(w.source, "install.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.vars("ABOX_ROOT", t.TempDir())
	w.vars("ABOX_SRC", w.source)
	installer, _ := filepath.EvalSymlinks(filepath.Join(w.source, "install.sh"))
	if code := w.h.Run(w.reg, "install", "--source", w.source, "--admin-user", "tester"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, w.h.Err.String())
	}
	if calls := w.h.Exec.Calls(); len(calls) != 1 || strings.Join(calls[0], " ") != "bash "+installer+" --admin-user tester" {
		t.Fatalf("exec %q", calls)
	}
	w = newWorld(t)
	w.vars("ABOX_ROOT", t.TempDir())
	if code := w.h.Run(w.reg, "install", "--source", w.source); code != 2 || len(w.h.Exec.Calls()) != 0 {
		t.Errorf("the client's install without a destination: %d %q", code, w.h.Exec.Calls())
	}
}

func TestInstallForwardsTheCredentialAndOptionFlags(t *testing.T) {
	w := newWorld(t)
	w.boxIs(ubuntu)
	w.staged()
	w.h.Runner.OnCmd(ssh("install.sh")).Prints("done\n")
	w.cleaned()
	if code := w.run("install", "admin@my-box.example", "--source", w.source, "--non-interactive", "--option", "github.auth=app", "--credential", "github_app_key=/root/k.pem"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := last(w.call("install").Cmd); !strings.HasSuffix(got, " sh bash "+dir+"/install.sh --admin-user admin --non-interactive --credential github_app_key=/root/k.pem --option github.auth=app") {
		t.Fatalf("%s", got)
	}
}

func TestTheInstallOffersTheWizardOnlyToABoxWithNoRepository(t *testing.T) {
	for _, tc := range []struct {
		name, list, needs string
		wizard            bool
	}{
		{"none", `{"repos":[]}`, "", true},
		{"two", `{"repos":["a/b","c/d"]}`, "", false},
		{"cannot say", "", "", true},
		// with no repo host, repos add cannot run
		{"no repo host", `{"repos":[]}`, `[{"contract":"repo-host@1","providers":["github"]}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.boxIs(ubuntu)
			w.staged()
			w.h.Runner.OnCmd(ssh("install.sh"))
			w.cleaned()
			if tc.needs != "" {
				w.h.Runner.OnCmd(ssh("auth status --json")).Prints(`{"credentials":[]}`)
				w.h.Runner.OnCmd(ssh("repos list --json")).Prints(tc.list)
				w.h.Runner.OnCmd(ssh("status --json")).Prints(`{"paused":true,"needs":` + tc.needs + `}`)
			}
			list := w.h.Runner.OnCmd(ssh("repos list"))
			if tc.list == "" {
				list.Exits(255).Complains("ssh: connect to host my-box.example: Connection refused\n")
			} else {
				list.Prints(tc.list)
			}
			w.h.Env.Executable = func() (string, error) { return "/usr/local/bin/abox", nil }
			w.h.Prompt.Answers = []string{"n"}
			if code := w.run("install", "admin@my-box.example", "--source", w.source); code != 0 {
				t.Fatalf("exit %d: %s", code, w.h.Err.String())
			}
			if !strings.Contains(w.call("install").Cmd.Describe(), "--no-repos-wizard") {
				t.Fatalf("the box's installer leaves the wizard to the client: %s", w.call("install").Cmd.Describe())
			}
			asked := len(w.h.Prompt.Questions) == 1 && w.h.Prompt.Questions[0] == "Add a repository? [Y/n] "
			if asked != tc.wizard {
				t.Fatalf("asked %q, out %q", w.h.Prompt.Questions, w.h.Out.String())
			}
			if tc.needs != "" {
				if out := w.h.Out.String(); !strings.Contains(out, "abox ext add github") || strings.Contains(out, "repos add") {
					t.Fatalf("out %q", out)
				}
				return
			}
			if !tc.wizard && !strings.Contains(w.h.Out.String(), "The box has 2 repositories (abox repos list). Add another with abox repos add") {
				t.Fatalf("out %q", w.h.Out.String())
			}
		})
	}
}

func TestInstallRefusesAMistypedExtensionBeforeSendingTheTree(t *testing.T) {
	w := newWorld(t)
	w.boxIs(ubuntu)
	if code := w.run("install", "admin@my-box.example", "--source", w.source, "--ext", "hindsigt"); code != 2 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if !strings.Contains(w.h.Err.String(), "--ext hindsigt: no such extension. The catalog has docker, hindsight. Did you mean hindsight?") {
		t.Errorf("err %q", w.h.Err.String())
	}
	if got := w.steps(); got != "preflight" {
		t.Errorf("steps %s", got)
	}
}

// The install's end says what the box lacks (App, repository, paused); a failed read keeps the fixed lines.
func TestTheInstallsNextStepsComeFromTheBox(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reads bool
		want  []string
	}{
		// the first box is the default: `abox VERB`
		{"read", true, []string{"abox ext add claude-code or abox ext add opencode", "abox github setup", "abox repos add", "abox standby off", "abox doctor", "abox web"}},
		{"unread", false, []string{"abox doctor", "abox web"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			// GitHub's shipped manifest in the tree: its declared setup is the step
			data, err := os.ReadFile("../../../../extensions/github/extension.json")
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(w.source, "extensions", "github", "extension.json")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
			w.boxIs(ubuntu)
			w.staged()
			w.h.Runner.OnCmd(ssh("install.sh"))
			w.cleaned()
			if tc.reads {
				w.h.Runner.OnCmd(ssh("auth status --json")).Prints(`{"credentials":[{"name":"github_token","owner":"github","sealed":false},{"name":"github_app_key","owner":"github","sealed":false,"not_connected":"sudo abox github setup"},{"name":"provider_x","sealed":true}]}`)
				w.h.Runner.OnCmd(ssh("repos list --json")).Prints(`{"repos":[]}`)
				w.h.Runner.OnCmd(ssh("status --json")).Prints(`{"paused":true,"needs":[{"contract":"agent-harness@1","providers":["claude-code","opencode"]}]}`)
			} else {
				w.h.Runner.OnCmd(ssh("auth status --json")).Exits(1)
			}
			if code := w.run("install", "admin@my-box.example", "--source", w.source, "--non-interactive"); code != 0 {
				t.Fatalf("exit %d: %s", code, w.h.Err.String())
			}
			out := w.h.Out.String()
			_, next, _ := strings.Cut(out, "next:\n")
			var got []string
			for _, line := range strings.Split(strings.TrimSpace(next), "\n") {
				cmd, _, _ := strings.Cut(strings.TrimSpace(line), "  ")
				got = append(got, cmd)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("next steps %q, want %q\n%s", got, tc.want, out)
			}
		})
	}
}

// Password sudo, no terminal: --non-interactive reads it on stdin; else the client's own reason is printed.
func TestANonInteractiveInstallTakesSudosPasswordOnStandardInput(t *testing.T) {
	setup := func(stdin string) *world {
		w := newWorld(t)
		w.h.Env.Session.In = strings.NewReader(stdin)
		w.boxIs(ubuntu)
		w.staged()
		w.h.Runner.OnCmd(ssh(`sudo -v -S`)).Prints("installed\n")
		w.h.Runner.OnCmd(ssh(`exec sudo -S -p "" -v`))
		w.h.Runner.OnCmd(ssh("install.sh")).Exits(97)
		w.cleaned()
		return w
	}
	w := setup("pw\n")
	if code := w.run("install", "admin@my-box.example", "--source", w.source, "--non-interactive"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if !strings.Contains(w.h.Out.String(), "installed\n") {
		t.Fatalf("out %q, asked %v", w.h.Out.String(), w.h.Prompt.Questions)
	}
	w = setup("")
	if code := w.run("install", "admin@my-box.example", "--source", w.source, "--non-interactive"); code == 0 {
		t.Fatal("exit 0 without a password")
	}
	if msg := w.h.Err.String(); strings.Contains(msg, "the installer failed") || !strings.Contains(msg, "needs a password") {
		t.Fatalf("the reason must be said: %s", msg)
	}
}
