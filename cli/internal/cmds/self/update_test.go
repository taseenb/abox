package self_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (w *world) knows(def bool) {
	w.h.Env.KnownBox = func(name string) (bool, error) { return name == "my-box", nil }
	w.h.Env.DefaultBox = func() (string, error) {
		if def {
			return "my-box", nil
		}
		return "", nil
	}
}

func (w *world) latestIs(version string) {
	w.releases.Redirects["https://github.com/taseenb/abox/releases/latest"] = "https://github.com/taseenb/abox/releases/tag/v" + version
}

func TestUpdateUpdatesThisMachineThenTheBox(t *testing.T) {
	for name, args := range map[string][]string{
		"the box named":   {"-b", "my-box", "update"},
		"the default box": {"update"},
	} {
		w := newWorld(t, "0.5.0")
		w.knows(true)
		w.latestIs("0.5.1")
		w.publish("0.5.1", binary("new"))
		w.newBinaryRuns("0.5.1")
		if code := w.run(args...); code != 0 {
			t.Fatalf("%s: exit %d: %s", name, code, w.h.Err.String())
		}
		if w.read(t, "abox") != string(binary("new")) {
			t.Fatalf("%s: this machine was not updated", name)
		}
		if len(w.upgrades) != 1 || w.boxes[0] != "my-box" {
			t.Fatalf("%s: upgrades %+v for %v", name, w.upgrades, w.boxes)
		}
		if u := w.upgrades[0]; u.Version != "0.5.1" || u.Reader == nil || u.DryRun || u.Yes {
			t.Fatalf("%s: %+v", name, u)
		}
		out := w.h.Out.String()
		want := "✓ Downloaded abox 0.5.1 · verified\n✓ Replaced " + w.exe + " · the previous kept as abox.prev\nthe box upgrade ran\n"
		if out != want {
			t.Fatalf("%s: this machine's steps, then the box's upgrade, one summary:\n%s\nwant:\n%s", name, out, want)
		}
		if def := strings.Contains(w.h.Err.String(), "abox: box my-box (default)"); def != (len(args) == 1) {
			t.Fatalf("%s: the default box is said when it was the choice: %q", name, w.h.Err.String())
		}
	}
}

func TestUpdatePassesItsFlagsAndTheVersionOn(t *testing.T) {
	w := newWorld(t, "0.5.1")
	w.knows(true)
	w.latestIs("0.5.1")
	if code := w.run("update", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if len(w.upgrades) != 1 || !w.upgrades[0].Yes || w.upgrades[0].Version != "0.5.1" || !strings.Contains(w.h.Out.String(), "already 0.5.1") {
		t.Fatalf("%+v %q", w.upgrades, w.h.Out.String())
	}

	w = newWorld(t, "0.5.0")
	w.knows(true)
	w.publish("0.5.1", binary("new"))
	if code := w.run("update", "--version", "v0.5.1", "--dry-run"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if len(w.upgrades) != 1 || !w.upgrades[0].DryRun || w.upgrades[0].Version != "0.5.1" {
		t.Fatalf("%+v", w.upgrades)
	}
	if w.read(t, "abox") != string(binary("old")) || strings.Join(w.files(t), ",") != "abox" || len(w.releases.Fetched) != 0 {
		t.Fatalf("a dry run changes and downloads nothing: %v %v", w.files(t), w.releases.Fetched)
	}
	if !strings.Contains(w.h.Out.String(), "would be updated here from 0.5.0 to 0.5.1") {
		t.Fatalf("%q", w.h.Out.String())
	}
}

func TestUpdateWithoutABoxUpdatesThisMachineOnly(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		def  bool
		note string
	}{
		"no box":        {[]string{"update", "--version", "0.5.1"}, false, "no box was updated"},
		"--client-only": {[]string{"update", "--version", "0.5.1", "--client-only"}, true, ""},
	} {
		w := newWorld(t, "0.5.0")
		w.knows(c.def)
		w.publish("0.5.1", binary("new"))
		w.newBinaryRuns("0.5.1")
		if code := w.run(c.args...); code != 0 {
			t.Fatalf("%s: exit %d: %s", name, code, w.h.Err.String())
		}
		if w.read(t, "abox") != string(binary("new")) || len(w.upgrades) != 0 {
			t.Fatalf("%s: abox %q, upgrades %+v", name, w.read(t, "abox"), w.upgrades)
		}
		if c.note != "" && !strings.Contains(w.h.Err.String(), c.note) {
			t.Fatalf("%s: %q", name, w.h.Err.String())
		}
	}
}

func TestUpdateStopsBeforeTheBoxWhenThisMachineFails(t *testing.T) {
	w := newWorld(t, "0.5.0")
	w.knows(true)
	w.publish("0.5.1", binary("new"))
	w.releases.Files[dl+"v0.5.1/SHA256SUMS"] = []byte(strings.Repeat("a", 64) + "  " + assetName("0.5.1") + "\n")
	if code := w.run("update", "--version", "0.5.1"); code != 1 || len(w.upgrades) != 0 {
		t.Fatalf("exit %d, upgrades %+v: %s", code, w.upgrades, w.h.Err.String())
	}

	w = newWorld(t, "0.5.0")
	w.knows(true)
	base := w.h.Env.Getenv
	w.h.Env.Getenv = func(k string) string {
		if k == "ABOX_NON_INTERACTIVE" {
			return "1"
		}
		return base(k)
	}
	w.publish("0.5.1", binary("new"))
	if code := w.run("update", "--version", "0.5.1"); code != 1 || !strings.Contains(w.h.Err.String(), "--yes") {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if len(w.releases.Fetched) != 0 || len(w.upgrades) != 0 || w.read(t, "abox") != string(binary("old")) {
		t.Fatalf("nothing is fetched or changed: %v %+v", w.releases.Fetched, w.upgrades)
	}
}

func TestUpdateRollbackLeavesTheBoxAlone(t *testing.T) {
	w := newWorld(t, "0.5.1")
	w.knows(true)
	if err := os.WriteFile(w.exe+".prev", binary("prev"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := w.run("-b", "my-box", "update", "--rollback"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if w.read(t, "abox") != string(binary("prev")) || len(w.upgrades) != 0 || !strings.Contains(w.h.Err.String(), "my-box is left as it is") {
		t.Fatalf("abox %q, upgrades %+v: %s", w.read(t, "abox"), w.upgrades, w.h.Err.String())
	}
	for _, args := range [][]string{{"update", "--rollback", "--dry-run"}, {"update", "now"}} {
		if code := w.run(args...); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

// boxWorld: ABOX_ROOT holds the instance and the installed tree; release next is published.
func boxWorld(t *testing.T, installed, next string) (*world, string) {
	t.Helper()
	w := newWorld(t, installed)
	root := t.TempDir()
	for path, body := range map[string]string{
		"etc/abox/instance.json": "{}",
		"opt/abox/VERSION":       installed + "\n",
		"opt/abox/bin/abox":      "#!/bin/sh\n",
	} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	src := t.TempDir()
	for name, body := range map[string]string{"install.sh": "#!/bin/bash\n", "lib/install.sh": "#!/bin/bash\n", "bin/abox": "#!/bin/bash\n", "VERSION": next + "\n",
		"README.md": "r\n", "web/dist/index.html": "ui\n", "extensions/docker/extension.json": "{}\n", "extensions/hindsight/extension.json": "{}\n"} {
		full := filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") || name == "bin/abox" {
			mode = 0o755
		}
		if err := os.WriteFile(full, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	elf := make([]byte, 64) // a Linux executable's header for this machine
	copy(elf, []byte{0x7f, 'E', 'L', 'F', 2, 1, 1})
	elf[16], elf[18], elf[20], elf[52], elf[54], elf[58] = 2, 62, 1, 64, 56, 64
	if runtime.GOARCH == "arm64" {
		elf[18] = 183
	}
	if err := os.MkdirAll(filepath.Join(src, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "dist", "abox_"+next+"_linux_"+runtime.GOARCH), elf, 0o755); err != nil {
		t.Fatal(err)
	}
	tree, err := remote.PackSource(context.Background(), w.h.Env.Session, src, remote.Arch(runtime.GOARCH))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256Hex(tree.Data)
	w.releases.Files[dl+"v"+next+"/SHA256SUMS"] = []byte(sum + "  abox-" + next + "-tree.tar.gz\n" + sha256Hex(elf) + "  abox_" + next + "_linux_" + runtime.GOARCH + "\n")
	w.releases.Files[dl+"v"+next+"/abox-"+next+"-tree.tar.gz"] = tree.Data
	w.latestIs(next)
	w.h.Env.Getenv = func(k string) string {
		switch k {
		case "ABOX_ROOT":
			return root
		case "ABOX_TEST":
			return "1"
		}
		return ""
	}
	return w, string(tree.Data)
}

// On a box `sudo abox update` unpacks the checked release into a root-owned directory for `abox upgrade`.
func TestOnABoxUpdateUpgradesTheBoxItself(t *testing.T) {
	for _, dry := range []bool{false, true} {
		w, _ := boxWorld(t, "0.4.0", "0.5.0")
		var unpacked []string
		w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == w.exe }).Responds(func(c sys.Cmd) sys.Result {
			dir := c.Args[len(c.Args)-1]
			if dry {
				dir = c.Args[len(c.Args)-2]
			}
			// "." the folder itself: opened to 0755 so the extensions' sandboxed accounts can read the tree
			for _, name := range []string{".", "bin/abox", "install.sh", "VERSION", "extensions/docker/extension.json"} {
				if info, err := os.Lstat(filepath.Join(dir, name)); err == nil {
					unpacked = append(unpacked, fmt.Sprintf("%s %o", name, info.Mode().Perm()))
				}
			}
			return sys.Result{Stdout: []byte("upgrade done\n")}
		})
		args := []string{"update"}
		if dry {
			args = append(args, "--dry-run")
		}
		if code := w.run(args...); code != 0 {
			t.Fatalf("dry %v: exit %d: %s", dry, code, w.h.Err.String())
		}
		calls := w.h.Runner.Recorded()
		if len(calls) != 1 || calls[0].Cmd.Name != w.exe {
			t.Fatalf("dry %v: %v", dry, w.h.Runner.Calls())
		}
		if got := strings.Join(unpacked, ", "); got != ". 755, bin/abox 755, install.sh 755, VERSION 644, extensions/docker/extension.json 644" {
			t.Fatalf("dry %v: unpacked %s", dry, got)
		}
		dir, _ := strings.CutPrefix(strings.Join(calls[0].Cmd.Args, " "), "upgrade --source ")
		dir = strings.TrimSuffix(dir, " --dry-run")
		want := "upgrade --source " + dir
		if dry {
			want += " --dry-run"
		}
		if got := strings.Join(calls[0].Cmd.Args, " "); got != want {
			t.Fatalf("dry %v: %q, want %q", dry, got, want)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("dry %v: %s is left behind (%v)", dry, dir, err)
		}
		if w.read(t, "abox") != string(binary("old")) || len(w.upgrades) != 0 {
			t.Fatalf("dry %v: the binary is the box's upgrade's business: %q %+v", dry, w.read(t, "abox"), w.upgrades)
		}
		if !strings.Contains(w.h.Out.String(), "✓ Downloaded abox 0.5.0 · verified\n") || w.h.Err.String() != "" {
			t.Fatalf("dry %v: %q %q", dry, w.h.Out.String(), w.h.Err.String())
		}
	}
}

func TestOnABoxUpdateFailsAsItsUpgradeDoesAndRefusesTheClientsFlags(t *testing.T) {
	w, _ := boxWorld(t, "0.4.0", "0.5.0")
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == w.exe }).Exits(3)
	if code := w.run("update"); code != 3 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	// the box's upgrade said its failure: the update's own details (the download, the unpacked tree) do not follow it
	if strings.Contains(w.h.Err.String(), "Details:") {
		t.Errorf("the update's details follow the upgrade's failure: %s", w.h.Err.String())
	}

	w, _ = boxWorld(t, "0.5.0", "0.5.0")
	if code := w.run("update"); code != 0 || !strings.Contains(w.h.Out.String(), "already runs abox 0.5.0") || len(w.h.Runner.Calls()) != 0 {
		t.Fatalf("exit %d: %q %v", code, w.h.Out.String(), w.h.Runner.Calls())
	}

	for _, flag := range []string{"--yes", "--client-only", "--rollback"} {
		w, _ = boxWorld(t, "0.4.0", "0.5.0")
		if code := w.run("update", flag); code != 2 || len(w.releases.Fetched) != 0 {
			t.Errorf("%s: exit %d, fetched %v", flag, code, w.releases.Fetched)
		}
	}
}

// On a box ABOX_RELEASE_BASE is refused first: the agents share the loopback and could serve their own release.
func TestOnABoxUpdateRefusesAReleaseBase(t *testing.T) {
	w, _ := boxWorld(t, "0.4.0", "0.5.0")
	plain := w.h.Env.Getenv
	w.h.Env.Getenv = func(k string) string {
		if k == "ABOX_RELEASE_BASE" {
			return "http://127.0.0.1:8123/download"
		}
		return plain(k)
	}
	code := w.run("update")
	msg := w.h.Err.String()
	if code == 0 || len(w.releases.Fetched) != 0 || len(w.h.Runner.Calls()) != 0 {
		t.Fatalf("exit %d, fetched %v, calls %v: %s", code, w.releases.Fetched, w.h.Runner.Calls(), msg)
	}
	for _, s := range []string{"ABOX_RELEASE_BASE", "agents", "abox update on your own machine", "sudo abox upgrade --source"} {
		if !strings.Contains(msg, s) {
			t.Errorf("%q is missing from %q", s, msg)
		}
	}
}

// On a box the 404 names root's gh (sudo keeps root's home), the client's update and --source.
func TestOnABoxThe404NamesRootsGHTheClientAndSource(t *testing.T) {
	w, _ := boxWorld(t, "0.4.0", "0.5.0")
	w.releases.Files = map[string][]byte{}
	w.releases.Redirects = map[string]string{}
	w.h.Runner.On("gh", "auth", "status").Exits(1)
	if code := w.run("update", "--version", "0.5.0"); code != 1 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	msg := w.h.Err.String()
	for _, s := range []string{"404", "sudo gh auth login", "abox update on your own machine", "sudo abox upgrade --source"} {
		if !strings.Contains(msg, s) {
			t.Errorf("%q is missing from %q", s, msg)
		}
	}
	if strings.Contains(msg, "ABOX_RELEASE_BASE") || strings.Contains(msg, "127.0.0.1") {
		t.Errorf("the mirror route is named on a box: %q", msg)
	}
}

// On a box -v goes on to the box's own upgrade, which shows its steps itself; the downloaded release is one step.
func TestOnABoxUpdatePassesVerboseToTheUpgrade(t *testing.T) {
	for _, verbose := range []bool{false, true} {
		w, _ := boxWorld(t, "0.4.0", "0.5.0")
		w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == w.exe })
		args := []string{"update"}
		if verbose {
			args = []string{"-v", "update"}
		}
		if code := w.run(args...); code != 0 {
			t.Fatalf("-v %v: exit %d: %s", verbose, code, w.h.Err.String())
		}
		calls := w.h.Runner.Recorded()
		if len(calls) != 1 || (calls[0].Cmd.Args[0] == "-v") != verbose || !strings.Contains(strings.Join(calls[0].Cmd.Args, " "), "upgrade --source ") {
			t.Fatalf("-v %v: %v", verbose, w.h.Runner.Calls())
		}
		if out := w.h.Out.String(); strings.Contains(out, "upgrading this box") != verbose || !strings.HasPrefix(out, "✓ Downloaded abox 0.5.0 · verified\n") {
			t.Errorf("-v %v: %q", verbose, out)
		}
	}
}
