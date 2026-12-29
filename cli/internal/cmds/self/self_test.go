package self_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/self"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

const dl = "https://github.com/taseenb/abox/releases/download/"

type world struct {
	h        *clitest.Harness
	reg      *cli.Registry
	dir, exe string
	releases *systest.FakeReleases
	upgrades []remote.UpgradeTo
	boxes    []string
	// boxErr: the box's upgrade fails with it; atUpgrade: this machine's abox as each box upgrade began
	boxErr    error
	atUpgrade []string
}

func (w *world) upgradeBox(_ context.Context, e *cli.Env, to remote.UpgradeTo) (cli.Result, error) {
	w.upgrades = append(w.upgrades, to)
	w.boxes = append(w.boxes, e.BoxName)
	data, _ := os.ReadFile(w.exe)
	w.atUpgrade = append(w.atUpgrade, string(data))
	if w.boxErr != nil {
		return nil, w.boxErr
	}
	return cli.Say("the box upgrade ran"), nil
}

// magic: the start of an executable of this machine's kind (the client checks downloads).
func magic() []byte {
	if runtime.GOOS == "darwin" {
		return []byte{0xcf, 0xfa, 0xed, 0xfe}
	}
	return []byte("\x7fELF")
}

func binary(label string) []byte { return append(magic(), []byte(" "+label)...) }

func newWorld(t *testing.T, current string) *world {
	t.Helper()
	old := buildinfo.Version
	buildinfo.Version = current
	t.Cleanup(func() { buildinfo.Version = old })
	dir := t.TempDir()
	w := &world{h: clitest.New(map[string]string{}), reg: cli.NewRegistry(), dir: dir, exe: filepath.Join(dir, "abox"), releases: &systest.FakeReleases{Files: map[string][]byte{}, Redirects: map[string]string{}}}
	if err := os.WriteFile(w.exe, binary("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.h.Env.Executable = func() (string, error) { return w.exe, nil }
	w.h.Env.Releases = w.releases
	self.Register(w.reg, w.upgradeBox)
	return w
}

func assetName(version string) string {
	return "abox_" + version + "_" + runtime.GOOS + "_" + runtime.GOARCH
}

func (w *world) publish(version string, bin []byte) {
	sum := sha256.Sum256(bin)
	w.releases.Files[dl+"v"+version+"/SHA256SUMS"] = []byte(hex.EncodeToString(sum[:]) + "  " + assetName(version) + "\n")
	w.releases.Files[dl+"v"+version+"/"+assetName(version)] = bin
}

func (w *world) newBinaryRuns(version string) {
	w.h.Runner.OnCmd(func(c sys.Cmd) bool {
		return strings.HasSuffix(c.Name, "abox.new") && len(c.Args) == 1 && c.Args[0] == "version"
	}).Prints("abox " + version + "\n")
}

func (w *world) run(args ...string) int { return w.h.Run(w.reg, args...) }

func (w *world) read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(w.dir, name))
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

func (w *world) files(t *testing.T) []string {
	t.Helper()
	list, err := os.ReadDir(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range list {
		names = append(names, e.Name())
	}
	return names
}

func TestSelfVersionSaysWhatThisIs(t *testing.T) {
	w := newWorld(t, "0.5.0")
	if code := w.run("self", "version"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	out := w.h.Out.String()
	for _, s := range []string{"abox 0.5.0", runtime.GOOS + "/" + runtime.GOARCH, w.exe, "no previous binary"} {
		if !strings.Contains(out, s) {
			t.Errorf("%q is missing from %q", s, out)
		}
	}
	if err := os.WriteFile(w.exe+".prev", binary("prev"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.h.Out.Reset()
	if code := w.run("self", "version", "--json"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	var got struct {
		Version  string `json:"version"`
		OS       string `json:"os"`
		Arch     string `json:"arch"`
		Path     string `json:"path"`
		Previous bool   `json:"previous"`
	}
	if err := json.Unmarshal(w.h.Out.Bytes(), &got); err != nil || got.Version != "0.5.0" || got.OS != runtime.GOOS || got.Arch != runtime.GOARCH || got.Path != w.exe || !got.Previous {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestSelfUpdateToTheLatestKeepsThePreviousBinary(t *testing.T) {
	w := newWorld(t, "0.5.0")
	w.releases.Redirects["https://github.com/taseenb/abox/releases/latest"] = "https://github.com/taseenb/abox/releases/tag/v0.5.1"
	w.publish("0.5.1", binary("new"))
	w.newBinaryRuns("0.5.1")
	if code := w.run("update"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if w.read(t, "abox") != string(binary("new")) || w.read(t, "abox.prev") != string(binary("old")) {
		t.Fatalf("abox %q, abox.prev %q", w.read(t, "abox"), w.read(t, "abox.prev"))
	}
	if names := w.files(t); strings.Join(names, ",") != "abox,abox.prev" {
		t.Fatalf("nothing else is left in the directory: %v", names)
	}
	info, _ := os.Stat(w.exe)
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v", info.Mode())
	}
	out := w.h.Out.String()
	for _, s := range []string{"0.5.0", "0.5.1", "abox.prev", "abox update --rollback"} {
		if !strings.Contains(out, s) {
			t.Errorf("%q is missing from %q", s, out)
		}
	}
	if !w.h.Runner.Called("abox.new version") {
		t.Fatalf("%v", w.h.Runner.Calls())
	}
}

func TestSelfUpdateToANamedVersion(t *testing.T) {
	for _, arg := range []string{"0.5.1", "v0.5.1"} {
		w := newWorld(t, "dev")
		w.publish("0.5.1", binary("new"))
		w.newBinaryRuns("0.5.1")
		if code := w.run("update", "--version", arg); code != 0 {
			t.Fatalf("%s: exit %d: %s", arg, code, w.h.Err.String())
		}
		if w.read(t, "abox") != string(binary("new")) {
			t.Fatalf("%s: not updated", arg)
		}
		for _, f := range w.releases.Fetched {
			if strings.HasSuffix(f, "/latest") {
				t.Errorf("a named version does not look up the latest: %v", w.releases.Fetched)
			}
		}
	}
}

func TestAnUpdateToTheVersionYouHaveChangesNothing(t *testing.T) {
	w := newWorld(t, "0.5.1")
	w.releases.Redirects["https://github.com/taseenb/abox/releases/latest"] = "https://github.com/taseenb/abox/releases/tag/v0.5.1"
	if code := w.run("update"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if !strings.Contains(w.h.Out.String(), "already") || strings.Join(w.files(t), ",") != "abox" || w.read(t, "abox") != string(binary("old")) {
		t.Fatalf("%q %v", w.h.Out.String(), w.files(t))
	}
	for _, f := range w.releases.Fetched {
		if strings.Contains(f, "abox_") {
			t.Fatalf("nothing to download: %v", w.releases.Fetched)
		}
	}
}

func TestAnUpdateThatCannotBeTrustedLeavesEverythingAsItWas(t *testing.T) {
	cases := map[string]func(w *world){
		"a checksum that does not match": func(w *world) {
			w.publish("0.5.1", binary("new"))
			w.releases.Files[dl+"v0.5.1/SHA256SUMS"] = []byte(strings.Repeat("a", 64) + "  " + assetName("0.5.1") + "\n")
			w.newBinaryRuns("0.5.1")
		},
		"a release that does not list the binary": func(w *world) {
			w.publish("0.5.1", binary("new"))
			w.releases.Files[dl+"v0.5.1/SHA256SUMS"] = []byte(strings.Repeat("a", 64) + "  abox_0.5.1_plan9_mips\n")
		},
		"a file that is not an executable of this machine": func(w *world) {
			w.publish("0.5.1", []byte("<html>not found</html>"))
			w.newBinaryRuns("0.5.1")
		},
		"a binary that does not run": func(w *world) {
			w.publish("0.5.1", binary("new"))
			w.h.Runner.OnCmd(func(c sys.Cmd) bool { return strings.HasSuffix(c.Name, "abox.new") }).Exits(126).Complains("cannot execute binary file\n")
		},
		"a binary that says another version": func(w *world) {
			w.publish("0.5.1", binary("new"))
			w.newBinaryRuns("0.4.0")
		},
		"a release that is not there": func(w *world) {},
	}
	for name, setup := range cases {
		w := newWorld(t, "0.5.0")
		setup(w)
		if code := w.run("update", "--version", "0.5.1"); code == 0 {
			t.Errorf("%s: exit 0", name)
		}
		if w.read(t, "abox") != string(binary("old")) || strings.Join(w.files(t), ",") != "abox" {
			t.Errorf("%s: the directory is %v, abox is %q", name, w.files(t), w.read(t, "abox"))
		}
	}
}

func TestADirectoryThatCannotBeWrittenIsExplained(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	w := newWorld(t, "0.5.0")
	w.publish("0.5.1", binary("new"))
	w.newBinaryRuns("0.5.1")
	if err := os.Chmod(w.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(w.dir, 0o700) }()
	code := w.run("update", "--version", "0.5.1")
	if code == 0 || !strings.Contains(w.h.Err.String(), w.dir) || !strings.Contains(w.h.Err.String(), "install-client.sh") {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
}

func TestOnlyOnePreviousBinaryIsKept(t *testing.T) {
	w := newWorld(t, "0.5.0")
	if err := os.WriteFile(w.exe+".prev", binary("ancient"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.publish("0.5.1", binary("new"))
	w.newBinaryRuns("0.5.1")
	if code := w.run("update", "--version", "0.5.1"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if w.read(t, "abox.prev") != string(binary("old")) {
		t.Fatalf("%q", w.read(t, "abox.prev"))
	}
}

func TestRollbackSwapsTheTwoAndCanBeUndone(t *testing.T) {
	w := newWorld(t, "0.5.1")
	if err := os.WriteFile(w.exe+".prev", binary("prev"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := w.run("update", "--rollback"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if w.read(t, "abox") != string(binary("prev")) || w.read(t, "abox.prev") != string(binary("old")) || strings.Join(w.files(t), ",") != "abox,abox.prev" {
		t.Fatalf("%v abox %q prev %q", w.files(t), w.read(t, "abox"), w.read(t, "abox.prev"))
	}
	if code := w.run("update", "--rollback"); code != 0 || w.read(t, "abox") != string(binary("old")) {
		t.Fatalf("a second rollback goes back: exit %d, abox %q", code, w.read(t, "abox"))
	}
}

func TestRollbackNeedsAPreviousBinaryAndNoVersion(t *testing.T) {
	w := newWorld(t, "0.5.1")
	if code := w.run("update", "--rollback"); code != 1 || !strings.Contains(w.h.Err.String(), "no previous") {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if code := w.run("update", "--rollback", "--version", "0.5.0"); code != 2 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	for _, bad := range []string{"latest", "../x", "0.5"} {
		w := newWorld(t, "0.5.1")
		if code := w.run("update", "--version", bad); code != 2 || len(w.h.Runner.Calls()) != 0 {
			t.Errorf("%q: exit %d: %s", bad, code, w.h.Err.String())
		}
	}
}

func TestTheDownloadedBinaryIsNeverRunBeforeItIsChecked(t *testing.T) {
	w := newWorld(t, "0.5.0")
	w.publish("0.5.1", binary("new"))
	w.releases.Files[dl+"v0.5.1/SHA256SUMS"] = []byte(strings.Repeat("0", 64) + "  " + assetName("0.5.1") + "\n")
	w.newBinaryRuns("0.5.1")
	_ = w.run("update", "--version", "0.5.1")
	if len(w.h.Runner.Calls()) != 0 {
		t.Fatalf("an unverified binary was executed: %v", w.h.Runner.Calls())
	}
	if bytes.Contains([]byte(strings.Join(w.files(t), ",")), []byte(".new")) {
		t.Fatalf("%v", w.files(t))
	}
}

func TestABinaryThatDoesNotRunSaysSo(t *testing.T) {
	w := newWorld(t, "0.5.0")
	w.publish("0.5.1", binary("new"))
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return strings.HasSuffix(c.Name, "abox.new") }).Exits(126).Complains("cannot execute binary file: Exec format error\n")
	if code := w.run("update", "--version", "0.5.1"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if msg := w.h.Err.String(); !strings.Contains(msg, "does not run here") || !strings.Contains(msg, "Exec format error") || !strings.Contains(msg, "Nothing was installed or changed") {
		t.Fatalf("%s", msg)
	}
}

func argAfter(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

// ghServes plays a signed-in gh: release view names tag; release download writes files["TAG/FILE"].
func (w *world) ghServes(tag string, files map[string][]byte) *[]string {
	dirs := &[]string{}
	w.h.Runner.On("gh", "auth", "status")
	w.h.Runner.On("gh", "release", "view").Prints(`{"tagName":"` + tag + `"}` + "\n")
	w.h.Runner.On("gh", "release", "download").Responds(func(c sys.Cmd) sys.Result {
		dir, file := argAfter(c.Args, "--dir"), argAfter(c.Args, "--pattern")
		*dirs = append(*dirs, dir)
		data, ok := files[c.Args[2]+"/"+file]
		if !ok {
			return sys.Result{ExitCode: 1, Stderr: []byte("no assets match the file pattern\n")}
		}
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
			return sys.Result{ExitCode: 1, Stderr: []byte(err.Error())}
		}
		return sys.Result{}
	})
	return dirs
}

// sums overrides the SHA256SUMS content
func privateRelease(version string, bin []byte, sums string) map[string][]byte {
	if sums == "" {
		sum := sha256.Sum256(bin)
		sums = hex.EncodeToString(sum[:]) + "  " + assetName(version) + "\n"
	}
	return map[string][]byte{"v" + version + "/SHA256SUMS": []byte(sums), "v" + version + "/" + assetName(version): bin}
}

// A private repository is 404 for anyone not signed in: the update reads it through gh and checks the same SHA256SUMS.
func TestAPrivateReleaseIsReadThroughGH(t *testing.T) {
	for _, args := range [][]string{{"update"}, {"update", "--version", "0.5.1"}} {
		w := newWorld(t, "0.5.0")
		dirs := w.ghServes("v0.5.1", privateRelease("0.5.1", binary("new"), ""))
		w.newBinaryRuns("0.5.1")
		if code := w.run(args...); code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, w.h.Err.String())
		}
		if w.read(t, "abox") != string(binary("new")) || w.read(t, "abox.prev") != string(binary("old")) || strings.Join(w.files(t), ",") != "abox,abox.prev" {
			t.Fatalf("%v: %v abox %q", args, w.files(t), w.read(t, "abox"))
		}
		for _, want := range []string{
			"gh auth status --hostname github.com",
			"gh release download v0.5.1 --repo github.com/taseenb/abox --pattern SHA256SUMS",
			"gh release download v0.5.1 --repo github.com/taseenb/abox --pattern " + assetName("0.5.1"),
		} {
			if !w.h.Runner.Called(want) {
				t.Errorf("%v: no %q in %v", args, want, w.h.Runner.Calls())
			}
		}
		if named := len(args) > 2; named == w.h.Runner.Called("gh release view") {
			t.Errorf("%v: gh release view is asked only for the newest release: %v", args, w.h.Runner.Calls())
		}
		if !strings.Contains(w.h.Err.String(), "through gh") && !strings.Contains(w.h.Err.String(), "asking gh") {
			t.Errorf("%v: the person is told: %s", args, w.h.Err.String())
		}
		for _, d := range *dirs {
			if _, err := os.Stat(d); !os.IsNotExist(err) {
				t.Errorf("%v: the download directory %s is left behind (%v)", args, d, err)
			}
		}
	}
}

func TestABinaryFromGHThatDoesNotMatchIsRefused(t *testing.T) {
	cases := map[string]string{
		"a checksum that does not match":          strings.Repeat("a", 64) + "  " + assetName("0.5.1") + "\n",
		"a release that does not list the binary": strings.Repeat("a", 64) + "  abox_0.5.1_plan9_mips\n",
	}
	for name, sums := range cases {
		w := newWorld(t, "0.5.0")
		w.ghServes("v0.5.1", privateRelease("0.5.1", binary("new"), sums))
		w.newBinaryRuns("0.5.1")
		if code := w.run("update"); code != 1 {
			t.Errorf("%s: exit %d", name, code)
		}
		if w.read(t, "abox") != string(binary("old")) || strings.Join(w.files(t), ",") != "abox" || w.h.Runner.Called("abox.new") {
			t.Errorf("%s: %v abox %q, calls %v", name, w.files(t), w.read(t, "abox"), w.h.Runner.Calls())
		}
		if msg := w.h.Err.String(); !strings.Contains(msg, "SHA256SUMS") {
			t.Errorf("%s: %s", name, msg)
		}
	}
	w := newWorld(t, "0.5.0")
	w.ghServes("v0.5.1", map[string][]byte{})
	if code := w.run("update", "--version", "0.5.1"); code != 1 || !strings.Contains(w.h.Err.String(), "no assets match") {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
}

func TestAPrivateReleaseWithoutGHNamesTheWaysIn(t *testing.T) {
	cases := map[string]func(w *world){
		"gh is not signed in": func(w *world) {
			w.h.Runner.On("gh", "auth", "status").Exits(1).Complains("You are not logged into any GitHub hosts.\n")
		},
		"gh is not installed": func(w *world) {
			w.h.Runner.On("gh", "auth", "status").Fails(fmt.Errorf("%w: gh", sys.ErrNotFound))
		},
	}
	for name, setup := range cases {
		for _, args := range [][]string{{"update"}, {"update", "--version", "0.5.1"}} {
			w := newWorld(t, "0.5.0")
			setup(w)
			if code := w.run(args...); code != 1 {
				t.Errorf("%s %v: exit %d", name, args, code)
			}
			msg := w.h.Err.String()
			for _, s := range []string{"404", "gh auth login", "ABOX_RELEASE_BASE=http://127.0.0.1:PORT/download abox update"} {
				if !strings.Contains(msg, s) {
					t.Errorf("%s %v: %q is missing from %q", name, args, s, msg)
				}
			}
			if strings.Count(msg, "abox: ") != 1 {
				t.Errorf("%s %v: one message: %q", name, args, msg)
			}
			if w.h.Runner.Called("gh release") || w.read(t, "abox") != string(binary("old")) || strings.Join(w.files(t), ",") != "abox" {
				t.Errorf("%s %v: calls %v, files %v", name, args, w.h.Runner.Calls(), w.files(t))
			}
		}
	}
}

// An ABOX_RELEASE_BASE release is used as it is: its 404 is its own, gh is never asked.
func TestAReleaseBaseIsNeverReplacedByGH(t *testing.T) {
	w := newWorld(t, "0.5.0")
	base := w.h.Env.Getenv
	w.h.Env.Getenv = func(key string) string {
		if key == "ABOX_RELEASE_BASE" {
			return "http://127.0.0.1:8123/download"
		}
		return base(key)
	}
	w.ghServes("v0.5.1", privateRelease("0.5.1", binary("new"), ""))
	for _, args := range [][]string{{"update"}, {"update", "--version", "0.5.1"}} {
		w.h.Err.Reset()
		if code := w.run(args...); code != 1 || !strings.Contains(w.h.Err.String(), "404") || strings.Contains(w.h.Err.String(), "gh auth login") {
			t.Errorf("%v: exit %d: %s", args, code, w.h.Err.String())
		}
	}
	if calls := w.h.Runner.Calls(); len(calls) != 0 {
		t.Fatalf("gh was asked: %v", calls)
	}
	for _, f := range w.releases.Fetched {
		if !strings.HasPrefix(f, "http://127.0.0.1:8123/") {
			t.Fatalf("only the release base is read: %v", w.releases.Fetched)
		}
	}
}
