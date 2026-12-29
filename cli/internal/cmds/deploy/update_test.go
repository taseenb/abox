package deploy_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cmds/deploy"
	"github.com/taseenb/abox/cli/internal/cmds/self"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

func (w *world) releaseTree(t *testing.T, public bool) (tree remote.Tree, files map[string][]byte) {
	t.Helper()
	src := makeTree(t, "0.44.1")
	tree, err := remote.PackSource(context.Background(), w.h.Env.Session, src, remote.ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	sum, bin := sha256.Sum256(tree.Data), sha256.Sum256(elfFor(62))
	files = map[string][]byte{
		"v0.44.1/SHA256SUMS": []byte(hex.EncodeToString(sum[:]) + "  abox-0.44.1-tree.tar.gz\n" +
			hex.EncodeToString(bin[:]) + "  abox_0.44.1_linux_amd64\n"),
		"v0.44.1/abox-0.44.1-tree.tar.gz": tree.Data,
	}
	if public {
		w.releases.Files = map[string][]byte{}
		for name, data := range files {
			w.releases.Files["https://github.com/taseenb/abox/releases/download/"+name] = data
		}
	}
	return tree, files
}

func (w *world) withUpdate(t *testing.T) {
	t.Helper()
	old := buildinfo.Version
	buildinfo.Version = "0.44.1"
	t.Cleanup(func() { buildinfo.Version = old })
	exe := filepath.Join(t.TempDir(), "abox")
	if err := os.WriteFile(exe, []byte("client"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.h.Env.Executable = func() (string, error) { return exe, nil }
	self.Register(w.reg, deploy.UpgradeBox(w.client))
}

func TestUpdateUpgradesAnOlderBoxAndLeavesACurrentOneAlone(t *testing.T) {
	w := newWorld(t, myBox)
	w.withUpdate(t)
	tree, _ := w.releaseTree(t, true)
	w.boxIs(ubuntu + "abox=0.43.1\n")
	w.staged()
	w.upgradeRules(false)
	w.cleaned()
	if code := w.run("-b", "my-box", "update", "--version", "0.44.1", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight,stage,upgrade --dry-run,upgrade,cleanup" {
		t.Fatalf("%s", got)
	}
	if w.call("stage").Stdin.Text() != string(tree.Data) {
		t.Fatal("the release's tree, byte for byte")
	}
	out := w.h.Out.String()
	if !strings.Contains(out, "abox is already 0.44.1 here") || !strings.Contains(out, "Sent abox 0.44.1 to my-box") {
		t.Fatalf("%q", out)
	}

	w = newWorld(t, myBox)
	w.withUpdate(t)
	w.releaseTree(t, true)
	w.boxIs(ubuntu + "abox=0.44.1\n")
	if code := w.run("-b", "my-box", "update", "--version", "0.44.1", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.steps(); got != "preflight" || !strings.Contains(w.h.Out.String(), "my-box already runs abox 0.44.1") || len(w.releases.Fetched) != 0 {
		t.Fatalf("%s %q %v", got, w.h.Out.String(), w.releases.Fetched)
	}
}

// A box older than the floor (life.RefuseTooOld) is refused before anything is sent: it reinstalls.
func TestUpdateRefusesABoxOlderThanTheFloor(t *testing.T) {
	w := newWorld(t, myBox)
	w.withUpdate(t)
	w.releaseTree(t, true)
	w.boxIs(ubuntu + "abox=0.43.0\n")
	if code := w.run("-b", "my-box", "update", "--version", "0.44.1", "--yes"); code != 1 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	want := "this box runs abox 0.43.0, and this release upgrades only from 0.43.1. Reinstall: run sudo abox uninstall, then install again"
	if got := w.steps(); got != "preflight" || !strings.Contains(w.h.Err.String(), want) {
		t.Fatalf("%s %q", got, w.h.Err.String())
	}
}

func TestABoxsReleaseIsReadThroughGH(t *testing.T) {
	w := newWorld(t, myBox)
	tree, files := w.releaseTree(t, false)
	w.h.Runner.On("gh", "auth", "status")
	w.h.Runner.On("gh", "release", "download").Responds(func(c sys.Cmd) sys.Result {
		dir, file := argAfter(c.Args, "--dir"), argAfter(c.Args, "--pattern")
		data, ok := files[c.Args[2]+"/"+file]
		if !ok {
			return sys.Result{ExitCode: 1, Stderr: []byte("no assets match the file pattern\n")}
		}
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
			return sys.Result{ExitCode: 1, Stderr: []byte(err.Error())}
		}
		return sys.Result{}
	})
	w.boxIs(ubuntu + "abox=0.43.1\n")
	w.staged()
	w.upgradeRules(false)
	w.cleaned()
	if code := w.run("-b", "my-box", "upgrade", "--release", "0.44.1", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if w.call("stage").Stdin.Text() != string(tree.Data) || !w.h.Runner.Called("gh release download v0.44.1 --repo github.com/taseenb/abox --pattern abox-0.44.1-tree.tar.gz") {
		t.Fatalf("%v", w.h.Runner.Calls())
	}
	if !strings.Contains(w.h.Err.String(), "through gh") {
		t.Fatalf("%s", w.h.Err.String())
	}

	w = newWorld(t, myBox)
	w.h.Runner.On("gh", "auth", "status").Exits(1).Complains("You are not logged into any GitHub hosts.\n")
	w.boxIs(ubuntu + "abox=0.43.1\n")
	if code := w.run("-b", "my-box", "upgrade", "--release", "0.44.1", "--yes"); code != 1 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	for _, s := range []string{"404", "gh auth login", "ABOX_RELEASE_BASE=http://127.0.0.1:PORT/download"} {
		if !strings.Contains(w.h.Err.String(), s) {
			t.Errorf("%q is missing from %q", s, w.h.Err.String())
		}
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

// From a client the box is checked and the release sent as steps, the box's plan and its own steps shown as it prints
// them; the summary is the box's, and the client adds none.
func TestTheClientsUpgradeIsStepsAndOneSummary(t *testing.T) {
	for _, version := range []string{"0.5.0", "0.6.0-dev"} {
		w := newWorld(t, myBox)
		w.source = makeTree(t, version)
		w.boxIs(ubuntu + "abox=0.4.0\n")
		w.staged()
		w.h.Runner.OnCmd(func(c sys.Cmd) bool {
			return c.Name == "ssh" && strings.Contains(last(c), `exec sudo -n abox`) && strings.Contains(last(c), "--dry-run")
		}).Prints("✓ Preflight · 17 ok\nupgrade plan\n")
		w.h.Runner.OnCmd(ssh(`exec sudo -n abox`)).Prints("✓ Snapshot · /var/lib/abox/upgrades/x\n✓ Units started\n" +
			"abox 0.4.0 -> " + version + " on this box. The snapshot is kept for a rollback.\nNext: sudo abox doctor\n")
		w.cleaned()
		if code := w.run("-b", "my-box", "upgrade", "--source", w.source, "--yes"); code != 0 {
			t.Fatalf("%s: exit %d: %s", version, code, w.h.Err.String())
		}
		out := w.h.Out.String()
		want := "✓ Checked my-box · abox 0.4.0\n✓ Sent abox " + version + " to my-box · "
		if !strings.HasPrefix(out, want) || !strings.Contains(out, "\n✓ Preflight · 17 ok\nupgrade plan\n✓ Snapshot · ") ||
			!strings.Contains(out, "Next: abox -b my-box doctor\n") {
			t.Errorf("%s: %q", version, out)
		}
		if strings.Contains(out, "my-box is upgraded") {
			t.Errorf("%s: the client adds a summary: %q", version, out)
		}
		if strings.Contains(out+w.h.Err.String(), "checking my-box ...") || strings.Contains(out+w.h.Err.String(), "upgrading my-box ...") {
			t.Errorf("%s: a progress line: %q %q", version, out, w.h.Err.String())
		}
	}
}

// From a client the box's plan shows its preflight (the line, the warning rows); the upgrade that follows runs the same
// preflight, whose line and rows are not shown again: each step once.
func TestTheClientShowsThePreflightOnce(t *testing.T) {
	w := newWorld(t, myBox)
	w.boxIs(ubuntu + "abox=0.21.4\n")
	w.staged()
	w.h.Runner.OnCmd(func(c sys.Cmd) bool {
		return c.Name == "ssh" && strings.Contains(last(c), `exec sudo -n abox`) && strings.Contains(last(c), "--dry-run")
	}).Prints("✓ Preflight · 16 ok, 1 planned, 1 warning\n  [warn] disk — 2 GiB free\n  [plan] OpenCode — will install v2.4.1\nupgrade plan\n")
	w.h.Runner.OnCmd(ssh(`exec sudo -n abox`)).Prints("✓ Preflight · 16 ok, 1 planned, 1 warning (0.1 s)\n  [warn] disk — 2 GiB free\n" +
		"✓ Snapshot · /var/lib/abox/upgrades/x\n✓ Units started\nabox 0.21.4 -> 0.5.0 on this box. The snapshot is kept for a rollback.\n" +
		"Next: sudo abox doctor\n")
	w.cleaned()
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source, "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	out := w.h.Out.String()
	if strings.Count(out, "✓ Preflight") != 1 || strings.Count(out, "[warn] disk") != 1 ||
		!strings.Contains(out, "  [plan] OpenCode — will install v2.4.1\nupgrade plan\n✓ Snapshot · ") {
		t.Errorf("%q", out)
	}
	oneNext(t, out, "Next: abox -b my-box doctor")
}

// The box draws its upgrade's steps on this terminal (--client-term); the plan never gets it.
func TestTheClientTermGoesToTheUpgradeAlone(t *testing.T) {
	w := newWorld(t, myBox)
	w.h.Env.ErrTTY = true
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.staged()
	w.upgradeRules(false)
	w.cleaned()
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source, "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	for _, c := range w.h.Runner.Recorded() {
		if label(c) != "upgrade" && label(c) != "upgrade --dry-run" {
			continue
		}
		if got, want := strings.Contains(last(c.Cmd), "--client-term"), label(c) == "upgrade"; got != want {
			t.Errorf("%s: --client-term %v, want %v: %s", label(c), got, want, last(c.Cmd))
		}
	}
}

// The box's own upgrade is quiet: a failed preflight shows its step, its failing row and the error, then its own
// details (the report's last lines) under Details:, once (nothing held is printed after); with -v the report is shown
// as it comes and nothing is held.
func TestTheBoxsUpgradeShowsItsStepsAndDetailsOnAFailure(t *testing.T) {
	for _, verbose := range []bool{false, true} {
		w := newWorld(t, remote.Box{Name: "prod", Dest: "admin@prod.example"})
		root := t.TempDir()
		for path, body := range map[string]string{
			filepath.Join(root, "etc/abox/instance.json"): `{"schema":"abox/instance@1","schema_version":1,"admin":{"name":"tester","home":"` +
				root + `/home/tester"}}`,
			filepath.Join(root, "opt/abox/VERSION"): "0.43.1\n",
			filepath.Join(w.source, "VERSION"):      "0.44.0\n",
		} {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		w.vars("ABOX_ROOT", root, "ABOX_TEST", "1", "ABOX_UPGRADE_HANDOVER", "1")
		w.h.Runner.On("bash").Exits(1).
			Prints("\n== preflight (read-only)\n  [ok]   privileges — root\n  [fail] commands — missing: sudo\n\npreflight: 1 ok, 0 planned, 0 warning(s), 1 failure(s)\n")
		args := []string{"upgrade", "--source", w.source}
		if verbose {
			args = append(args, "-v")
		}
		if code := w.h.Run(w.reg, args...); code != 1 {
			t.Fatalf("-v %v: exit %d: %q %q", verbose, code, w.h.Out.String(), w.h.Err.String())
		}
		out, errOut := w.h.Out.String(), w.h.Err.String()
		if !strings.Contains(out, "✗ Preflight · 1 ok, 1 failure\n") || !strings.Contains(errOut, "abox: the new release's preflight failed. Nothing was changed.\n") {
			t.Errorf("-v %v: %q %q", verbose, out, errOut)
		}
		if held := strings.Contains(errOut, "Details:\n") && strings.Contains(errOut, "  [ok]   privileges — root\n"); held == verbose {
			t.Errorf("-v %v: the report held %v: %q", verbose, held, errOut)
		}
		if n := strings.Count(errOut, "Details"); n > 1 || strings.Contains(errOut, "preflight (target release, read-only)") {
			t.Errorf("-v %v: the held details follow the failure's own: %q", verbose, errOut)
		}
		if shown := strings.Contains(out, "  [ok]   privileges — root\n"); shown != verbose {
			t.Errorf("-v %v: the report shown %v: %q", verbose, shown, out)
		}
		if !strings.Contains(out, "  [fail] commands — missing: sudo\n") {
			t.Errorf("-v %v: the failing row is not shown: %q", verbose, out)
		}
	}
}
