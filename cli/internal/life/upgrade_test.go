package life

import (
	"context"
	"errors"
	"github.com/taseenb/abox/cli/internal/engine"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func releaseTree(t *testing.T, dir, version string, api int) string {
	t.Helper()
	files := map[string]string{"VERSION": version + "\n", "lib/install.sh": "#!/bin/bash\n", "bin/abox": "#!/bin/bash\n",
		"dist/abox_" + version + "_linux_amd64": "#!/bin/sh\n", "lib/upgrade.sh": "# contract\n", "web/dist/index.html": "<html>"}
	if api >= 0 {
		files["lib/upgrade.sh"] = "# contract\nUPGRADE_API=" + string(rune('0'+api)) + "\n"
	}
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func env(vars map[string]string) func(string) string { return func(k string) string { return vars[k] } }

func TestHandoverWanted(t *testing.T) {
	dir := t.TempDir()
	src := releaseTree(t, filepath.Join(dir, "src"), "1.2.3", 1)
	noAPI := releaseTree(t, filepath.Join(dir, "noapi"), "1.2.3", -1)
	zero := releaseTree(t, filepath.Join(dir, "zero"), "1.2.3", 0)
	noBin := releaseTree(t, filepath.Join(dir, "nobin"), "1.2.3", 1)
	if err := os.Remove(filepath.Join(noBin, "bin/abox")); err != nil {
		t.Fatal(err)
	}
	// the source reached through a link: its own dist/ binary is still its own
	link := filepath.Join(dir, "link")
	if err := os.Symlink(src, link); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(dir, "opt/abox/bin/abox")
	own := filepath.Join(src, "dist/abox_1.2.3_linux_amd64")
	built := filepath.Join(dir, "tmp/abox-binary.x/abox_1.2.3_linux_amd64") // a temporary build is never the source's own
	for _, c := range []struct {
		name, source, exe string
		vars              map[string]string
		want              bool
	}{
		{"the installed binary hands over", src, installed, nil, true},
		{"the guard", src, installed, map[string]string{"ABOX_UPGRADE_HANDOVER": "1"}, false},
		{"no API", noAPI, installed, nil, false},
		{"an API older than ours", zero, installed, nil, false},
		{"no bin/abox", noBin, installed, nil, false},
		{"the target's own binary", src, own, nil, false},
		{"its own binary through a linked source path", link, own, nil, false},
		{"a temporary build", src, built, map[string]string{"ABOX_BINARY_BUILT": built}, true},
	} {
		if got := HandoverWanted(sys.OSFS{NoSync: true}, env(c.vars), c.source, c.exe); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if UpgradeAPIOf(sys.OSFS{NoSync: true}, src) != 1 || UpgradeAPIOf(sys.OSFS{NoSync: true}, noAPI) != -1 {
		t.Error("UpgradeAPIOf")
	}
}

func upgradeRun(t *testing.T, b *upgradeBox, installExit int) (string, *[]Handover) {
	t.Helper()
	src := releaseTree(t, filepath.Join(b.root, "src"), "0.0.1-test", 1)
	if err := os.WriteFile(b.p.Instance, []byte(`{"schema":"abox/instance@1","schema_version":1,"extensions":{"hindsight":{"version":"1.0.0","status":"installed","v":3,"origin":"abox"}},"admin":{"name":"tester","home":"`+
		filepath.Join(b.root, "home/tester")+`"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.run.On("bash", filepath.Join(src, "lib/install.sh"), "--source", src, "--admin-user", "tester", "--check")
	b.run.On("bash", filepath.Join(src, "lib/install.sh"), "--source", src, "--admin-user", "tester", "--non-interactive").Exits(installExit)
	b.units("abox-opencode.service")
	b.u.S.Getenv = env(map[string]string{"ABOX_UPGRADE_HANDOVER": "1", "ABOX_TEST": "1"})
	var handed []Handover
	return src, &handed
}

func (b *upgradeBox) runUpgrade(src string, dry bool, handed *[]Handover) error {
	return b.u.Run(UpgradeRun{Exe: "/elsewhere/abox", Replace: func(h Handover) error { *handed = append(*handed, h); return nil }}, src, dry)
}

func TestUpgradeRefusesBeforeAnythingChanges(t *testing.T) {
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	for _, c := range []struct {
		name, source, want string
		prepare            func()
	}{
		{"missing source", filepath.Join(b.root, "nope"), "source directory not found: " + filepath.Join(b.root, "nope"), nil},
		{"no installer", b.root, b.root + "/lib/install.sh is missing. Is the source an abox release?", nil},
		{"not JSON", src, b.p.Instance + " is not a valid abox/instance@1 manifest (not a JSON object), so the upgrade stopped. Nothing was changed",
			func() { _ = os.WriteFile(b.p.Instance, []byte("not json"), 0o644) }},
		{"future instance schema", src, "the instance schema 3 is newer than this release supports (1). abox does not downgrade",
			func() {
				_ = os.WriteFile(b.p.Instance, []byte(`{"schema":"abox/instance@1","schema_version":3,"admin":{"name":"tester","home":"/home/tester"}}`), 0o644)
			}},
		{"future config schema", src, "the configuration schema 5 is newer than this release supports (4). abox does not downgrade",
			func() {
				_ = os.WriteFile(b.p.Instance, []byte(`{"schema":"abox/instance@1","schema_version":1,"admin":{"name":"tester","home":"/home/tester"}}`), 0o644)
				_ = os.WriteFile(filepath.Join(b.p.Etc, "config.json"), []byte(`{"schema_version":5}`), 0o644)
			}},
		{"an unknown key", src, b.p.Instance + ` is not a valid abox/instance@1 manifest (unknown key "x"), so the upgrade stopped. Nothing was changed`,
			func() {
				_ = os.WriteFile(b.p.Instance, []byte(`{"schema":"abox/instance@1","schema_version":1,"x":1,"admin":{"name":"tester","home":"/home/tester"}}`), 0o644)
			}},
		{"a mistyped key", src, b.p.Instance + " is not a valid abox/instance@1 manifest (account.uid: not a number), so the upgrade stopped. Nothing was changed",
			func() {
				_ = os.WriteFile(b.p.Instance, []byte(`{"schema":"abox/instance@1","schema_version":1,"account":{"uid":"1001"},"admin":{"name":"tester","home":"/home/tester"}}`), 0o644)
			}},
		{"no admin", src, "the instance manifest has no admin account",
			func() {
				_ = os.WriteFile(b.p.Instance, []byte(`{"schema":"abox/instance@1","schema_version":1}`), 0o644)
			}},
	} {
		if c.prepare != nil {
			c.prepare()
		}
		err := b.runUpgrade(c.source, false, handed)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
		if entries, _ := os.ReadDir(b.u.SnapshotRoot()); len(entries) != 0 {
			t.Errorf("%s: a snapshot was taken", c.name)
		}
	}
	if len(*handed) != 0 {
		t.Errorf("handed over under the guard: %v", *handed)
	}
}

func TestUpgradeHandsOver(t *testing.T) {
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	b.u.S.Getenv = env(map[string]string{"ABOX_TEST": "1"})
	if err := b.runUpgrade(src, true, handed); err != nil {
		t.Fatal(err)
	}
	want := "bash " + filepath.Join(src, "bin/abox") + " upgrade --source " + src + " --dry-run"
	if len(*handed) != 1 || (*handed)[0].Program+" "+strings.Join((*handed)[0].Args, " ") != want ||
		strings.Join((*handed)[0].Env, " ") != "ABOX_UPGRADE_HANDOVER=1" {
		t.Fatalf("hand-over %+v, want %s with ABOX_UPGRADE_HANDOVER=1", *handed, want)
	}
	if b.out.String() != "   handing over to the upgrader of the release being installed (0.0.1-test)\n" {
		t.Errorf("stdout %q", b.out.String())
	}
}

// The way down stops at downTo: an update below it is refused, a dry run too, before anything changes (no snapshot, no
// unit stopped, no hand-over); the floor itself, a -dev of it and later releases go on.
func TestAnUpdateBelowTheFloorIsRefusedBeforeAnythingChanges(t *testing.T) {
	const refusal = "abox 0.45 goes down only to 0.44.0. Run abox update --version 0.44.0"
	for _, c := range []struct {
		version string
		dry     bool
		want    string
	}{
		{"0.43.1", false, refusal},
		{"0.43.1", true, refusal},
		{"0.9.4", false, refusal},
		{"0.43.1-dev", false, refusal},
		{"0.0.1-test", false, ""},
		{"0.44.0", false, ""},
		{"0.44.0-dev", false, ""},
		{"0.44.0", true, ""},
		{"0.45.0", false, ""},
	} {
		b := newUpgradeBox(t)
		_, handed := upgradeRun(t, b, 0)
		installed := filepath.Join(b.p.Tree, "VERSION")
		if err := os.Chmod(installed, 0o644); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, installed, "0.45.1\n", 0o444)
		src := releaseTree(t, filepath.Join(b.root, "src-"+c.version), c.version, 1)
		b.u.S.Getenv = env(map[string]string{"ABOX_TEST": "1"})
		_ = os.WriteFile(filepath.Join(b.p.Etc, "config.json"), []byte(`{"schema_version":4}`), 0o644)
		err := b.runUpgrade(src, c.dry, handed)
		if c.want == "" {
			if err != nil || len(*handed) != 1 {
				t.Errorf("%s (dry %v): %v, handed over %d times", c.version, c.dry, err, len(*handed))
			}
			continue
		}
		if err == nil || err.Error() != c.want {
			t.Errorf("%s (dry %v): %v, want %q", c.version, c.dry, err, c.want)
		}
		if len(*handed) != 0 {
			t.Errorf("%s: handed over", c.version)
		}
		if slices.ContainsFunc(b.run.Calls(), func(call string) bool { return strings.HasPrefix(call, "systemctl") }) {
			t.Errorf("%s: a unit changed: %q", c.version, b.run.Calls())
		}
		if _, err := os.Stat(b.u.SnapshotRoot()); err == nil {
			t.Errorf("%s: a snapshot was taken", c.version)
		}
	}
}

func TestUpgradePlanChangesNothing(t *testing.T) {
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	_ = os.WriteFile(filepath.Join(b.p.Etc, "config.json"), []byte(`{"schema_version":4}`), 0o644)
	if err := b.runUpgrade(src, true, handed); err != nil {
		t.Fatal(err)
	}
	want := "   preflight (target release, read-only)\n✓ Preflight\nupgrade plan\n" +
		"  from:        abox 1.2.3-dev (" + b.p.Tree + ")\n" +
		"  to:          abox 0.0.1-test (" + src + ")\n" +
		"  snapshot:    " + b.u.SnapshotRoot() + "/<UTC-stamp>/{etc,tree,units,data,ext}\n" +
		"  rollback:    automatic: the tree, the configuration, the units and the data of the extensions that the upgrade changed\n" +
		"  doctor:      runs as the installer's last step\n"
	if b.out.String() != want {
		t.Errorf("plan:\n%s\nwant\n%s", b.out.String(), want)
	}
	if _, err := os.Stat(b.u.SnapshotRoot()); err == nil {
		t.Error("the dry run took a snapshot")
	}
}

func TestUpgradeSucceedsAndRecords(t *testing.T) {
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	if err := b.runUpgrade(src, false, handed); err != nil {
		t.Fatalf("%v\n%s", err, b.out.String())
	}
	out := b.out.String()
	dir := filepath.Join(b.u.SnapshotRoot(), "20261114T010203Z")
	for _, line := range []string{"   log: " + b.p.LogDir + "/upgrade-20261114T010203Z.log\n", "   upgrading abox 1.2.3-dev -> 0.0.1-test\n",
		"✓ Snapshot · " + dir + "\n", "   installing abox 0.0.1-test from " + src + "\n", "✓ Units started\n",
		"   upgrade complete: 1.2.3-dev -> 0.0.1-test\n",
		"abox 1.2.3-dev -> 0.0.1-test on this box. The snapshot is kept for a rollback.\nNext: sudo abox doctor\n"} {
		if !strings.Contains(out, line) {
			t.Errorf("no %q in\n%s", line, out)
		}
	}
	if log := b.read(filepath.Join(b.p.LogDir, "upgrade-20261114T010203Z.log")); !strings.Contains(log, "   upgrading abox 1.2.3-dev -> 0.0.1-test\n") ||
		!strings.Contains(log, "✓ Units started\n") {
		t.Errorf("the log has not the run: %q", log)
	}
	if rec := b.read(filepath.Join(dir, "snapshot.json")); !strings.Contains(rec, `"status": "ok"`) {
		t.Errorf("record: %s", rec)
	}
	manifest := b.read(b.p.Instance)
	for _, want := range []string{`"to": "0.0.1-test"`} {
		if !strings.Contains(manifest, want) {
			t.Errorf("manifest has no %s: %s", want, manifest)
		}
	}
	for _, c := range b.run.Recorded() {
		if c.Cmd.Name != "bash" {
			continue
		}
		for _, kv := range c.Cmd.Env {
			if strings.HasPrefix(kv, "ABOX_COLOR=") {
				t.Errorf("a child gets %s", kv)
			}
		}
		if !strings.Contains(" "+strings.Join(c.Cmd.Unset, " ")+" ", " ABOX_COLOR ") {
			t.Errorf("a child may inherit ABOX_COLOR: %v", c.Cmd.Args)
		}
		install := slices.Contains(c.Cmd.Args, "--non-interactive")
		if got := len(c.Cmd.ExtraFiles) == 1 && slices.Contains(c.Cmd.Env, sys.ApplyLockFDEnv+"=3"); got != install {
			t.Errorf("%v: holds the apply lock %v (extra files %d)", c.Cmd.Args, got, len(c.Cmd.ExtraFiles))
		}
	}
	calls := strings.Join(b.run.Calls(), "\n")
	stop := strings.Index(calls, "systemctl stop abox-agentd.service abox-opencode.service abox-web.service")
	if stop < 0 || stop > strings.Index(calls, "--non-interactive") {
		t.Error("the units were not stopped before the install")
	}
}

func TestUpgradeFailureRollsBack(t *testing.T) {
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 1)
	_ = os.WriteFile(filepath.Join(b.p.Etc, "config.json"), []byte(`{"schema_version":4,"assignee":"x"}`), 0o644)
	if err := b.runUpgrade(src, false, handed); err != ErrReported {
		t.Fatalf("%v", err)
	}
	dir := filepath.Join(b.u.SnapshotRoot(), "20261114T010203Z")
	out := b.out.String() + b.err.String()
	for _, line := range []string{"✗ Installing abox 0.0.1-test failed\n", "✓ Rolled back to abox 1.2.3-dev\n",
		"The upgrade failed. abox 1.2.3-dev is back as it was. Snapshot: " + dir + "\n",
		"Full log: sudo abox logs (" + b.p.LogDir + "/upgrade-20261114T010203Z.log)\nNext: sudo abox doctor\n"} {
		if !strings.Contains(out, line) {
			t.Errorf("no %q in\n%s", line, out)
		}
	}
	rec := b.read(filepath.Join(dir, "snapshot.json"))
	if !strings.Contains(rec, `"status": "failed"`) || !strings.Contains(rec, `"rollback": "ok"`) {
		t.Errorf("record: %s", rec)
	}
	if got := b.read(filepath.Join(b.p.Etc, "config.json")); got != `{"schema_version":4,"assignee":"x"}` {
		t.Errorf("the deployed config after the rollback: %q", got)
	}
}

// A busy apt is waited for between the log and the snapshot; a signal while waiting ends the upgrade, nothing stopped.
func TestUpgradeWaitsForAptBeforeTheSnapshot(t *testing.T) {
	holder := sys.AptHolder{Lock: "/var/lib/dpkg/lock", Pid: 7, Name: "apt-get"}
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	asked := 0
	b.u.AptBusy = func() (sys.AptHolder, bool) { asked++; return holder, asked <= 2 }
	b.u.Sleep = func(time.Duration) {}
	if err := b.runUpgrade(src, false, handed); err != nil {
		t.Fatalf("%v\n%s", err, b.out.String())
	}
	out := b.out.String()
	wait := strings.Index(out, "   waiting for apt or dpkg to finish (/var/lib/dpkg/lock is held by apt-get (pid 7))\n")
	done := strings.Index(out, "   apt and dpkg are done\n")
	snap := strings.Index(out, "✓ Snapshot · ")
	if wait < 0 || done < wait || snap < done || strings.Index(out, "   log: ") > wait {
		t.Errorf("the wait is not between the log and the snapshot:\n%s", out)
	}

	b = newUpgradeBox(t)
	src, handed = upgradeRun(t, b, 0)
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	b.u.Ctx = stopped
	b.u.AptBusy = func() (sys.AptHolder, bool) { return holder, true }
	b.u.Sleep = func(time.Duration) { t.Error("slept after the signal") }
	if err := b.runUpgrade(src, false, handed); !errors.Is(err, sys.ErrInterrupted) {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(b.err.String()+b.out.String(), "abox: interrupted while waiting for apt or dpkg. Nothing was changed.\n") {
		t.Errorf("not said:\n%s%s", b.out.String(), b.err.String())
	}
	if entries, _ := os.ReadDir(b.u.SnapshotRoot()); len(entries) != 0 {
		t.Errorf("a snapshot was taken: %v", entries)
	}
	for _, c := range b.run.Calls() {
		if strings.HasPrefix(c, "systemctl stop ") {
			t.Errorf("a unit was stopped: %s", c)
		}
	}
}

// failingInstall answers the install child: it records the convergences it started (if any) and fails.
func (b *upgradeBox) failingInstall(started string) *string {
	var snapshot string
	b.run.OnCmd(func(c sys.Cmd) bool { return c.Name == "bash" && slices.Contains(c.Args, "--non-interactive") }).Responds(func(c sys.Cmd) sys.Result {
		for _, kv := range c.Env {
			if dir, ok := strings.CutPrefix(kv, engine.UpgradeSnapshotEnv+"="); ok {
				snapshot = dir
				if started != "" {
					_ = os.WriteFile(filepath.Join(dir, engine.ConvergeStartedFile), []byte(started), 0o600)
				}
			}
		}
		return sys.Result{ExitCode: 1}
	})
	return &snapshot
}

// A failed install that started converging Memory rolls back with its data restored; one that never reached it, nothing.
func TestUpgradeRollbackRestoresTheDataOfTheExtensionsItConverged(t *testing.T) {
	for _, converged := range []bool{true, false} {
		b := newUpgradeBox(t)
		src := filepath.Join(b.root, "src")
		started := ""
		if converged {
			started = "docker\nhindsight\n"
		}
		snapshot := b.failingInstall(started)
		b.run.OnCmd(memoryHook("restore"))
		b.units("abox-opencode.service", "abox-hindsight.service")
		_, handed := upgradeRun(t, b, 1)
		b.memory()
		if err := b.runUpgrade(src, false, handed); err != ErrReported {
			t.Fatalf("converged %v: %v", converged, err)
		}
		dir := filepath.Join(b.u.SnapshotRoot(), "20261114T010203Z")
		if *snapshot != dir {
			t.Errorf("the child was given the snapshot %q, want %q", *snapshot, dir)
		}
		out := b.out.String() + b.err.String()
		calls := strings.Join(b.run.Calls(), "\n")
		restored := strings.Contains(calls, " restore restore ") && strings.Contains(calls, "/hindsight/main.ts "+dir+"/data/hindsight")
		said := strings.Contains(out, "   restoring extension hindsight's data from "+dir+"/data/hindsight\n")
		if restored != converged || said != converged || strings.Contains(out, "restoring extension docker") {
			t.Errorf("converged %v: restored %v, said %v\n%s", converged, restored, said, out)
		}
		if converged {
			if !strings.Contains(out, "The upgrade failed. abox 1.2.3-dev is back as it was.") {
				t.Errorf("the restore is not reported:\n%s", out)
			}
			if strings.LastIndex(calls, "systemctl start abox-opencode.service") > strings.Index(calls, " restore restore ") {
				t.Errorf("the data were restored before the units started again:\n%s", calls)
			}
		}
		if strings.Contains(out, "sudo abox ext restore") {
			t.Errorf("converged %v: the manual hint after an automatic restore (or none needed):\n%s", converged, out)
		}
	}
}

func TestUpgradeRollbackSaysWhenTheDataCouldNotBeRestored(t *testing.T) {
	b := newUpgradeBox(t)
	src := filepath.Join(b.root, "src")
	b.failingInstall("hindsight\n")
	b.run.OnCmd(memoryHook("restore")).Exits(1)
	b.units("abox-opencode.service", "abox-hindsight.service")
	_, handed := upgradeRun(t, b, 1)
	b.memory()
	if err := b.runUpgrade(src, false, handed); err != ErrReported {
		t.Fatal(err)
	}
	dir := filepath.Join(b.u.SnapshotRoot(), "20261114T010203Z")
	out := b.out.String() + b.err.String()
	for _, line := range []string{"abox: warning: could not restore extension hindsight's data: hook main.ts failed (exit 1). " +
		"Once the extension is running again, run sudo abox ext restore hindsight " + dir + "/data/hindsight\n",
		"✗ Rollback incomplete\n", "The upgrade failed, and the rollback did not finish. Stop the abox units, then copy back these folders:\n",
		"  tree:  " + dir + "/tree  -> " + b.p.Tree + "\n"} {
		if !strings.Contains(out, line) {
			t.Errorf("no %q in\n%s", line, out)
		}
	}
	if rec := b.read(filepath.Join(dir, "snapshot.json")); !strings.Contains(rec, `"rollback": "failed"`) {
		t.Errorf("record: %s", rec)
	}
}

// version: the installed tree's release.
func (b *upgradeBox) version(v string) {
	b.t.Helper()
	path := filepath.Join(b.p.Tree, "VERSION")
	_ = os.Remove(path) // read-only
	writeTestFile(b.t, path, v+"\n", 0o444)
}

// An update from too old a release is refused before its preflight: nothing is changed.
func TestAnUpdateFromBeforeTheFloorIsRefusedBeforeTheSnapshot(t *testing.T) {
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	b.version("0.43.0")
	before := b.read(b.p.Instance)
	err := b.runUpgrade(src, false, handed)
	if err == nil || err.Error() != "this box runs abox 0.43.0, and this release upgrades only from 0.43.1. Reinstall: run sudo abox uninstall, then install again" {
		t.Fatalf("%v", err)
	}
	if entries, _ := os.ReadDir(b.u.SnapshotRoot()); len(entries) != 0 {
		t.Error("a snapshot was taken")
	}
	if calls := strings.Join(b.run.Calls(), "\n"); strings.Contains(calls, "bash") || strings.Contains(calls, "systemctl") ||
		b.read(b.p.Instance) != before {
		t.Errorf("the preflight ran, a unit was touched, or the manifest changed:\n%s", calls)
	}
}

func TestRefuseTooOld(t *testing.T) {
	for _, ok := range []string{"0.43.1", "0.43.1-dev", "0.43.2", "0.44.0-dev", "0.44.0", "1.0.0"} {
		if err := RefuseTooOld(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, old := range []string{"0.43.0", "0.9.4", "0.43.0-dev", "0.43.1b", "unknown", ""} {
		want := "this box runs abox " + old + ", and this release upgrades only from 0.43.1. Reinstall: run sudo abox uninstall, then install again"
		if err := RefuseTooOld(old); err == nil || err.Error() != want {
			t.Errorf("%s: %v", old, err)
		}
	}
}

// The rollback stops a template's instances, never the template by its bare name.
func TestTheRollbackStopsTheTemplatesInstances(t *testing.T) {
	b := newUpgradeBox(t)
	b.units("abox-opencode.service")
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	for _, unit := range []string{"abox-admin@.service", "abox-workspace@.service"} {
		writeTestFile(t, filepath.Join(b.p.Systemd, unit), "[Service]\n", 0o644)
	}
	b.run = &systest.FakeRunner{}
	b.u.S.Runner = b.run
	b.units("abox-opencode.service")
	b.u.Rollback(dir)
	calls := strings.Join(b.run.Calls(), "\n") + "\n"
	for _, want := range []string{"systemctl stop abox-admin@*.service\n", "systemctl stop abox-workspace@*.service\n"} {
		if !strings.Contains(calls, want) {
			t.Errorf("no %q in\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "systemctl stop abox-admin@.service") || strings.Contains(calls, "systemctl stop abox-workspace@.service") {
		t.Errorf("a template stopped by its bare name:\n%s", calls)
	}
}

// A template the failed release added is disabled, never `disable --now` (systemd refuses to stop a bare template).
func TestTheRollbackDisablesAnAddedTemplateWithoutStoppingIt(t *testing.T) {
	b := newUpgradeBox(t)
	b.units("abox-opencode.service")
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(b.p.Systemd, "abox-x@.service"), "[Service]\n", 0o644)
	b.run = &systest.FakeRunner{}
	b.u.S.Runner = b.run
	b.run.On("systemctl", "disable", "--now", "abox-x@.service").Exits(1).
		Complains("Failed to stop abox-x@.service: Unit name abox-x@.service is missing the instance name.\n")
	b.units("abox-opencode.service")
	b.err.Reset()
	b.u.Rollback(dir)
	calls := strings.Join(b.run.Calls(), "\n") + "\n"
	stop, disable := strings.Index(calls, "systemctl stop abox-x@*.service\n"), strings.Index(calls, "systemctl disable abox-x@.service\n")
	if stop < 0 || disable < stop || strings.Contains(calls, "disable --now abox-x@.service") {
		t.Errorf("want the pattern stop, then disable alone:\n%s", calls)
	}
	if strings.Contains(b.err.String(), "abox-x@") {
		t.Errorf("a warning: %s", b.err.String())
	}
}

// A negative instance schema_version is said as one.
func TestANegativeInstanceSchemaIsSaidAsOne(t *testing.T) {
	if err := (&Upgrade{}).refuseFutureSchema(&box.Instance{SchemaVersion: -1}); err == nil ||
		err.Error() != "the instance manifest's schema_version is negative: -1" {
		t.Errorf("%v", err)
	}
}

// The floor's refusal names the series that refuses: a release's or a -dev build's, else this release.
func TestTheFloorNamesTheRunningSeries(t *testing.T) {
	for v, want := range map[string]string{"0.45.0": "abox 0.45", "1.2.3-dev": "abox 1.2", "0.45.1b": "This release",
		"unknown": "This release", "0.0.1-golden": "abox 0.0", "": "This release"} {
		if got := seriesOf(v); got != want {
			t.Errorf("%q: %q, want %q", v, got, want)
		}
	}
}
