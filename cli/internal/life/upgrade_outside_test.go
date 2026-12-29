package life

import (
	"github.com/taseenb/abox/cli/internal/engine"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// The snapshot copies the outside catalog (not what waits for consent); the rollback restores it before the data.

func outsideBox(t *testing.T) (*upgradeBox, string) {
	t.Helper()
	b := newUpgradeBox(t)
	writeOutside(t, b.p, "hello", helloTree())
	writeTestFile(t, filepath.Join(box.OutsideCatalog(b.p), ".staged", "0123abcd", "extension.json"), "{}", 0o600)
	if err := os.Chmod(box.OutsideCatalog(b.p), box.OutsideCatalogMode); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, b.p.Instance, `{"schema":"abox/instance@1","schema_version":1,"extensions":{`+
		`"hello":{"version":"1.0.0","status":"installed","v":3,"origin":"abox","journal":[{"n":1,"kind":"credential","key":"x_key","undo":"remove","gen":1}]}}}`+"\n", 0o644)
	return b, filepath.Join(box.OutsideCatalog(b.p), "hello", ext.OutsideTree)
}

func TestTheSnapshotKeepsTheOutsideCatalogAndTheRollbackPutsItBack(t *testing.T) {
	b, tree := outsideBox(t)
	b.units("abox-opencode.service")
	var hooks [][]string
	b.run.On("systemd-run").Responds(func(c sys.Cmd) sys.Result { hooks = append(hooks, c.Args); fillDump(c); return sys.Result{} })
	dir, err := b.u.CreateSnapshot("/src/release")
	if err != nil {
		t.Fatalf("%v\n%s%s", err, b.out.String(), b.err.String())
	}
	kept := filepath.Join(dir, "ext")
	if info, err := os.Stat(kept); err != nil || info.Mode().Perm() != box.OutsideCatalogMode {
		t.Fatalf("the snapshot's ext: %v %v", info, err)
	}
	for _, f := range []string{"hello/source.json", "hello/tree/extension.json", "hello/tree/data/backup"} {
		if _, err := os.Lstat(filepath.Join(kept, f)); err != nil {
			t.Errorf("the snapshot has no ext/%s", f)
		}
	}
	if _, err := os.Lstat(filepath.Join(kept, ".staged")); err == nil {
		t.Error("the snapshot keeps the trees that wait for consent")
	}
	if len(hooks) != 1 {
		t.Fatalf("hooks run: %q", hooks)
	}
	if _, props, _, exec := transient(t, hooks[0]); !slices.Equal(exec, []string{filepath.Join(tree, "data/backup"), ext.SandboxDump}) ||
		!strings.Contains(strings.Join(props, "\n"), filepath.Join(dir, "data", "hello")) {
		t.Errorf("the backup: %q %q", props, exec)
	}

	if err := os.RemoveAll(filepath.Join(box.OutsideCatalog(b.p), "hello")); err != nil {
		t.Fatal(err)
	}
	writeOutside(t, b.p, "other", helloTree())
	writeTestFile(t, filepath.Join(dir, engine.ConvergeStartedFile), "hello\n", 0o600)
	b.run = &systest.FakeRunner{}
	b.u.S.Runner = b.run
	b.units("abox-opencode.service")
	hooks = nil
	b.run.On("systemd-run").Responds(func(c sys.Cmd) sys.Result { hooks = append(hooks, c.Args); return sys.Result{} })
	if !b.u.Rollback(dir) {
		t.Fatalf("the rollback did not verify:\n%s", b.err.String())
	}
	if _, err := os.Lstat(filepath.Join(box.OutsideCatalog(b.p), "other")); err == nil {
		t.Error("the rollback kept what the new release added to the outside catalog")
	}
	if b.read(filepath.Join(tree, "data/backup")) != "#!/bin/sh\n" {
		t.Error("the rollback did not put hello's tree back")
	}
	if info, err := os.Stat(box.OutsideCatalog(b.p)); err != nil || info.Mode().Perm() != box.OutsideCatalogMode {
		t.Errorf("the restored catalog: %v %v", info, err)
	}
	if len(hooks) != 1 {
		t.Fatalf("hooks run: %q", hooks)
	}
	if _, _, _, exec := transient(t, hooks[0]); !slices.Equal(exec, []string{filepath.Join(tree, "data/restore"), ext.SandboxDump}) {
		t.Errorf("the restore: %q", exec)
	}
}

// targetBinary: the target tree's test build (life.BinaryPlan's under ABOX_TEST), which says its version.
func targetBinary(t *testing.T, b *upgradeBox, src string) string {
	t.Helper()
	dist := filepath.Join(src, "dist", "abox-testhooks_0.0.1-test_linux_"+runtime.GOARCH)
	writeTestFile(t, dist, "#!/bin/sh\n", 0o755)
	b.run.On(dist, "version").Prints("abox 0.0.1-test\n")
	return dist
}

// The target's own binary checks the outside extensions before the hand-over and the preflight: an older release must
// never take over a box that has them.
func TestTheTargetChecksTheOutsideExtensionsFirst(t *testing.T) {
	const ok = `{"ok": true, "extensions": [{"ok": true, "id": "hello", "version": "1.0.0", "digest": "sha256:aa", "problems": [], "notes": []}]}`
	const bad = `{"ok": false, "extensions": [{"ok": false, "id": "hello", "version": "1.0.0", "digest": "sha256:aa",
  "problems": ["hello: [Service] Foo= is not a key an outside unit may use"], "notes": []}]}`
	const refused = "outside extension hello 1.0.0 does not pass abox 0.0.1-test's checks (hello: [Service] Foo= is not a key " +
		"an outside unit may use). Nothing was changed. Update it to a version that passes with sudo abox ext update hello " +
		"--ref REF, or remove it with sudo abox ext remove hello. Or upgrade to a release that supports it"
	const predates = "abox 0.0.1-test cannot check this box's outside extensions. Nothing was changed. " +
		"Remove them first with sudo abox ext remove ID, or upgrade to a release that supports them"
	for _, c := range []struct {
		name     string
		outside  bool
		answer   string
		exit     int
		handover bool
		want     string
		said     []string
	}{
		{"none, nothing asked", false, "", 0, false, "", nil},
		{"they pass", true, ok, 0, false, "", []string{"   checking the outside extensions with abox 0.0.1-test\n",
			"   outside extension hello 1.0.0: ok\n"}},
		// A provider built for an older contract revision passes, its warning said
		{"a warning", true, `{"ok": true, "extensions": [{"ok": true, "id": "hello", "version": "1.0.0", "digest": "sha256:aa",
  "problems": [], "notes": [], "warnings": ["provides.repo-host@1: built for repo-host@1 revision 1"]}]}`, 0, false, "",
			[]string{"   outside extension hello 1.0.0: ok\n",
				"abox: warning: outside extension hello: provides.repo-host@1: built for repo-host@1 revision 1\n"}},
		{"a problem", true, bad, 1, false, refused, []string{"abox: hello: [Service] Foo= is not a key an outside unit may use\n"}},
		{"a release that predates them", true, "abox: unknown flag: --installed\n", 2, false, predates, nil},
		{"no answer it reads", true, "", 1, false, predates, nil},
		{"before the hand-over", true, bad, 1, true, refused, nil},
		{"then the hand-over", true, ok, 0, true, "", nil},
	} {
		b := newUpgradeBox(t)
		src, handed := upgradeRun(t, b, 0)
		if c.handover {
			b.u.S.Getenv = env(map[string]string{"ABOX_TEST": "1"})
		}
		if c.outside {
			writeOutside(t, b.p, "hello", helloTree())
		}
		dist := targetBinary(t, b, src)
		check := dist + " ext validate --installed --json"
		var told string
		b.run.On(dist, "ext", "validate", "--installed", "--json").Responds(func(c2 sys.Cmd) sys.Result {
			told = strings.Join(c2.Env, " ")
			return sys.Result{Stdout: []byte(c.answer), ExitCode: c.exit}
		})
		err := b.runUpgrade(src, true, handed)
		if got := ""; err != nil {
			got = err.Error()
			if got != c.want {
				t.Errorf("%s: %q, want %q", c.name, got, c.want)
			}
		} else if c.want != "" {
			t.Errorf("%s: no refusal, want %q", c.name, c.want)
		}
		calls := b.run.Calls()
		at := slices.Index(calls, check)
		if (at >= 0) != c.outside {
			t.Errorf("%s: the target asked %v: %q", c.name, at >= 0, calls)
		}
		if c.outside && told != "ABOX_SRC="+src {
			t.Errorf("%s: the target's binary was told %q", c.name, told)
		}
		if preflight := slices.IndexFunc(calls, func(s string) bool { return strings.HasSuffix(s, " --check") }); c.want != "" && preflight >= 0 ||
			c.outside && preflight >= 0 && preflight < at {
			t.Errorf("%s: the preflight ran before the check or after a refusal: %q", c.name, calls)
		}
		if got := len(*handed) == 1; got != (c.handover && c.want == "") {
			t.Errorf("%s: handed over %v", c.name, *handed)
		}
		for _, line := range c.said {
			if !strings.Contains(b.out.String()+b.err.String(), line) {
				t.Errorf("%s: no %q in\n%s%s", c.name, line, b.out.String(), b.err.String())
			}
		}
	}
}

// Without a hand-over the outside extensions are checked once, under the lock; with one, once before it.
func TestTheUpgradeChecksTheOutsideExtensionsOnce(t *testing.T) {
	const ok = `{"ok": true, "extensions": [{"ok": true, "id": "hello", "version": "1.0.0", "digest": "sha256:aa", "problems": [], "notes": []}]}`
	const bad = `{"ok": false, "extensions": [{"ok": false, "id": "hello", "version": "2.0.0", "digest": "sha256:bb",
  "problems": ["hello: [Service] Foo= is not a key an outside unit may use"], "notes": []}]}`
	validate := []string{"ext", "validate", "--installed", "--json"}
	checks := func(calls []string, check string) []int {
		var at []int
		for i, c := range calls {
			if c == check {
				at = append(at, i)
			}
		}
		return at
	}

	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	writeOutside(t, b.p, "hello", helloTree())
	dist := targetBinary(t, b, src)
	var locked bool
	b.run.On(dist, validate...).Responds(func(sys.Cmd) sys.Result {
		l, err := sys.AcquireApplyLock(t.Context(), b.p.Etc, func(string) string { return "" }, 0)
		if err == nil {
			l.Release()
		}
		locked = err != nil
		return sys.Result{Stdout: []byte(bad), ExitCode: 1}
	})
	err := b.runUpgrade(src, false, handed)
	if err == nil || !strings.HasPrefix(err.Error(), "outside extension hello 2.0.0 does not pass abox 0.0.1-test's checks") || !locked {
		t.Fatalf("the check: %v (under the lock %v)", err, locked)
	}
	calls := b.run.Calls()
	preflight := slices.IndexFunc(calls, func(s string) bool { return strings.HasSuffix(s, " --check") })
	if at := checks(calls, dist+" "+strings.Join(validate, " ")); len(at) != 1 || at[0] < preflight || at[0] != len(calls)-1 {
		t.Errorf("no hand-over: the checks and the preflight: %q", calls)
	}
	if entries, _ := os.ReadDir(UpgradeSnapshots(b.p)); len(entries) != 0 {
		t.Errorf("a snapshot was taken: %v", entries)
	}

	b = newUpgradeBox(t)
	src, handed = upgradeRun(t, b, 0)
	b.u.S.Getenv = env(map[string]string{"ABOX_TEST": "1"})
	writeOutside(t, b.p, "hello", helloTree())
	dist = targetBinary(t, b, src)
	b.run.On(dist, validate...).Prints(ok)
	if err := b.runUpgrade(src, false, handed); err != nil {
		t.Fatal(err)
	}
	if at := checks(b.run.Calls(), dist+" "+strings.Join(validate, " ")); len(at) != 1 || len(*handed) != 1 {
		t.Errorf("a hand-over: checks at %v, handed %v: %q", at, *handed, b.run.Calls())
	}
}

// A target tree with no binary for this machine cannot check them: refused before anything changes.
func TestATargetWithNoBinaryCannotCheckTheOutsideExtensions(t *testing.T) {
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	writeOutside(t, b.p, "hello", helloTree())
	err := b.runUpgrade(src, true, handed)
	want := "abox 0.0.1-test cannot check this box's outside extensions: there is no abox binary for linux/" + runtime.GOARCH + " in " + src + "/dist"
	if err == nil || !strings.HasPrefix(err.Error(), want) || !strings.HasSuffix(err.Error(), "Nothing was changed") {
		t.Fatalf("%v, want %s...", err, want)
	}
	if calls := b.run.Calls(); slices.ContainsFunc(calls, func(s string) bool { return strings.Contains(s, "validate") || strings.HasSuffix(s, " --check") }) {
		t.Errorf("asked: %q", calls)
	}
}
