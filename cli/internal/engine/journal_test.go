package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// withoutOpenCode: inst as left by a converge that stopped before recording its OpenCode pieces.
func withoutOpenCode(inst *ext.Installed) {
	inst.Journal = slices.DeleteFunc(inst.Journal, func(e ext.Entry) bool { return e.Kind == ext.KindSkill })
	for i, e := range inst.Journal {
		if e.Kind == ext.KindPlugin {
			inst.Journal[i].Data.SHA256 = ""
		}
	}
}

// A converge failing mid-step sweeps nothing: the old version's effects stay, of their generation; the next converge
// finishes it and its sweep, one entry per effect.
func TestAConvergeThatFailsMidStepConvergesAgainCleanly(t *testing.T) {
	w := newExtWorld(t)
	d := w.desired(extTestConfig)
	w.mustApply(d)
	first := w.state()["ext-test"].Journal
	worker, agentFile := filepath.Join(w.p.Systemd, "abox-ext-test-worker.service"), filepath.Join(w.home, ".config/ext-test/agent.json")
	w.edit("ext-test", func(m map[string]any) {
		m["version"] = "1.1.0"
		m["files"] = m["files"].([]any)[:1]
		delete(object(m, "services"), "worker")
		object(object(m, "services"), "ext-test")["run"] = []any{"/bin/true", "1.1.0"} // a unit's text changes: its units reload
	})
	fail := true
	w.onSystemctl = func(c sys.Cmd) sys.Result {
		if fail && strings.Join(c.Args, " ") == "daemon-reload" {
			return sys.Result{ExitCode: 1}
		}
		return sys.Result{}
	}
	if err := w.e.Apply(d); err == nil || !strings.Contains(err.Error(), "systemctl daemon-reload: exit 1") {
		t.Fatalf("apply: %v", err)
	}
	failed := w.state()["ext-test"]
	gen := failed.Journal.Gen()
	if failed.Status != ext.StatusFailed || gen != first.Gen() || !there(t, worker) || !there(t, agentFile) ||
		!failed.Journal.Has(ext.KindUnit, "abox-ext-test-worker.service") || !failed.Journal.Has(ext.KindFile, "~/.config/ext-test/agent.json") ||
		w.run.Called("systemctl disable --now abox-ext-test-worker.service") {
		t.Fatalf("a failed converge swept: %+v", failed.Journal)
	}
	if e, _ := failed.Journal.Get(ext.KindUnit, "abox-ext-test.service"); e.Gen != gen {
		t.Errorf("the unit written ahead of the failure: %+v", e)
	}
	if e, _ := failed.Journal.Get(ext.KindUserUnit, "ext-test-agent.service"); e.Gen != first.Gen() {
		t.Errorf("a step the failure did not reach: %+v", e)
	}

	fail = false
	calls := len(w.run.Calls())
	w.mustApply(d)
	after := w.state()["ext-test"]
	again := w.run.Calls()[calls:]
	if after.Status != ext.StatusInstalled || after.Journal.Gen() != gen+1 || there(t, worker) || there(t, agentFile) ||
		after.Journal.Has(ext.KindUnit, "abox-ext-test-worker.service") || after.Journal.Has(ext.KindFile, "~/.config/ext-test/agent.json") ||
		slices.Contains(w.recorded("units", ""), "abox-ext-test-worker.service") || !slices.Contains(again, "systemctl disable --now abox-ext-test-worker.service") {
		t.Fatalf("the next converge: %+v\ncalls %q", after.Journal, again)
	}
	seen, ns := map[string]bool{}, map[int64]bool{}
	for _, e := range after.Journal {
		if seen[e.Kind+" "+e.Key] || ns[e.N] || e.N < 1 || e.Gen != after.Journal.Gen() && !e.Data.Left {
			t.Errorf("entry %+v", e)
		}
		seen[e.Kind+" "+e.Key], ns[e.N] = true, true
	}
	for _, e := range first {
		if now, ok := after.Journal.Get(e.Kind, e.Key); ok && now.N != e.N {
			t.Errorf("an entry asserted again took another n: %+v, was %+v", now, e)
		}
	}
	if n := ext.JournalSeq(w.manifest()); n < after.Journal.MaxN() {
		t.Errorf("journal_n %d is behind the journal's %d", n, after.Journal.MaxN())
	}
	if changes, err := w.e.Plan(d); err != nil || len(changes) != 0 {
		t.Errorf("a plan after: %+v %v", changes, err)
	}
}

// The sweep: an update that remakes a unit keeps it (new generation, same n); one that no longer makes it removes it; a
// data folder no longer declared stays, said, until declared again.
func TestAnUpdatesSweepKeepsWhatItMakesAgainAndTakesWhatItDoesNot(t *testing.T) {
	w := newExtWorld(t)
	d := w.desired(extTestConfig)
	w.mustApply(d)
	service, worker := filepath.Join(w.p.Systemd, "abox-ext-test.service"), filepath.Join(w.p.Systemd, "abox-ext-test-worker.service")
	was, _ := w.state()["ext-test"].Journal.Get(ext.KindUnit, "abox-ext-test-worker.service")

	w.edit("ext-test", func(m map[string]any) { m["version"] = "1.1.0" })
	calls := len(w.run.Calls())
	w.mustApply(d)
	inst := w.state()["ext-test"]
	now, _ := inst.Journal.Get(ext.KindUnit, "abox-ext-test-worker.service")
	if slices.ContainsFunc(w.run.Calls()[calls:], func(c string) bool { return strings.Contains(c, "disable") }) || !there(t, worker) ||
		now.Gen != inst.Journal.Gen() || now.Gen == was.Gen || now.N != was.N {
		t.Errorf("an update that keeps the worker: %+v (was %+v), calls %q", now, was, w.run.Calls()[calls:])
	}

	w.edit("ext-test", func(m map[string]any) {
		m["version"] = "1.2.0"
		delete(object(m, "services"), "worker")
		bothData(m)
	})
	calls = len(w.run.Calls())
	w.mustApply(d)
	inst = w.state()["ext-test"]
	got := w.run.Calls()[calls:]
	disable, reload, reset := slices.Index(got, "systemctl disable --now abox-ext-test-worker.service"), slices.Index(got, "systemctl daemon-reload"),
		slices.Index(got, "systemctl reset-failed abox-ext-test-worker.service")
	if disable < 0 || reset < disable || there(t, worker) || !there(t, service) || inst.Journal.Has(ext.KindUnit, "abox-ext-test-worker.service") ||
		!inst.Journal.Has(ext.KindUnit, "abox-ext-test.service") || slices.Contains(w.recorded("units", ""), "abox-ext-test-worker.service") {
		t.Errorf("an update that drops the worker: %+v, calls %q", inst.Journal, got)
	}
	if reload < 0 {
		t.Errorf("no daemon-reload: %q", got)
	}

	w.edit("ext-test", func(m map[string]any) {
		m["version"] = "1.3.0"
		object(m, "data")["dirs"] = []any{"/var/lib/ext-test"}
	})
	w.out.Reset()
	w.mustApply(d)
	inst = w.state()["ext-test"]
	if e, _ := inst.Journal.Get(ext.KindDataDir, "~/.local/share/ext-test"); !e.Data.Left || !slices.Equal(inst.Left().Dirs, []string{"~/.local/share/ext-test"}) ||
		!strings.Contains(w.out.String(), "kept the data ~/.local/share/ext-test, because ext-test no longer declares it. Run sudo abox ext purge ext-test to delete it") {
		t.Errorf("a data folder no longer declared: %+v\n%s", e, w.text())
	}
	if dirs, _, _ := inst.Purges(); !slices.Contains(dirs, "~/.local/share/ext-test") {
		t.Errorf("a purge forgets the folder left: %q", dirs)
	}
	w.edit("ext-test", func(m map[string]any) {
		m["version"] = "1.4.0"
		bothData(m)
	})
	w.mustApply(d)
	if inst = w.state()["ext-test"]; len(inst.Left().Dirs) != 0 || !inst.Journal.Has(ext.KindDataDir, "~/.local/share/ext-test") {
		t.Errorf("declared again: %+v", inst.Journal)
	}
}

// A removal is one replay of the remove entries; the remnant stays. Rows: the gaps the journal closes, and the shared
// package a removal must not take.

// A packaged unit abox enabled is disabled before its package goes; one active before stays.
func TestARemovalDisablesThePackagedUnitAboxEnabled(t *testing.T) {
	for _, activeBefore := range []bool{false, true} {
		w := newExtWorld(t)
		w.edit("ext-test", func(m map[string]any) { object(m, "packages")["units"] = []any{"ext-test-pkg.service"} })
		w.run.On("dpkg-query", "-L", "ext-test-pkg").Prints("/usr/lib/systemd/system/ext-test-pkg.service\n")
		w.onSystemctl = func(c sys.Cmd) sys.Result {
			if slices.Equal(c.Args, []string{"is-active", "--quiet", "ext-test-pkg.service"}) && !activeBefore {
				return sys.Result{ExitCode: 3}
			}
			return sys.Result{}
		}
		w.mustApply(w.desired(extTestConfig))
		if e, _ := w.state()["ext-test"].Journal.Get(ext.KindPackagedUnit, "ext-test-pkg.service"); e.Data.Enabled == activeBefore {
			t.Fatalf("active before %v: the entry %+v", activeBefore, e)
		}
		w.mustApply(ext.Desired{})
		calls := w.run.Calls()
		disable, remove := slices.Index(calls, "systemctl disable --now ext-test-pkg.service"), slices.Index(calls, "apt-get remove -y ext-test-pkg")
		if activeBefore && disable >= 0 || !activeBefore && (disable < 0 || remove < disable) {
			t.Errorf("active before %v: disabled at %d, the package removed at %d: %q", activeBefore, disable, remove, calls)
		}
	}
}

// The removal undoes the plugin's entries, not its manifest's: with neither naming it, the shim, runtime folder and
// configuration file still go.
func TestARemovalTakesThePluginsConfigurationByItsEntry(t *testing.T) {
	w := newPluginWorld(t)
	w.release("1.0.0", pluginPackage(pluginIndex))
	w.mustApply(w.desired(pluginConfig))
	config := filepath.Join(w.home, ".ext-oc", "config.json")
	writeTestFile(t, config, "{}\n", 0o600) // what the OpenCode render writes
	if !w.state()["ext-oc"].Journal.Has(ext.KindPluginConfig, "~/.ext-oc/config.json") {
		t.Fatalf("no entry for the configuration: %+v", w.state()["ext-oc"].Journal)
	}
	w.release("1.0.0", nil)
	bare, err := w.e.Cat["ext-oc"].Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.e.update("ext-oc", func(i *ext.Installed) { i.Manifest = bare }); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(w.cat, "ext-oc")); err != nil {
		t.Fatal(err)
	}
	if err := w.e.Load(); err != nil {
		t.Fatal(err)
	}
	w.mustApply(w.desired(`{"extensions": {}}`))
	w.gone(w.shim, w.runtime, config, w.cache())
	if _, ok := w.state()["ext-oc"]; ok || len(w.kept()) != 0 {
		t.Errorf("a record stayed: %+v %+v", w.state(), w.kept())
	}
}

// A purge removes the images its remnant holds, by their entries: the catalog's manifest no longer names them.
func TestThePurgeRemovesTheImagesItsRemnantHolds(t *testing.T) {
	w := newExtWorld(t)
	writeTestFile(t, filepath.Join(w.catalog, "docker", ext.ManifestFile), `{"id": "docker", "version": "1.0.0", "name": "Docker",
  "description": "The engine, for the engine's tests.", "icon": "icon.png"}`, 0o644)
	writeIcon(t, filepath.Join(w.catalog, "docker"))
	const app = "ghcr.io/o/app:1.0@sha256:" + testDigest
	w.edit("ext-test", func(m map[string]any) {
		m["requires"] = []any{"docker"}
		m["capabilities"] = map[string]any{"docker": map[string]any{"images": map[string]any{"app": app}}}
	})
	w.run.On("docker", "image", "inspect", app).Once() // present: nothing to pull
	w.mustApply(w.desired(`{"extensions": {"docker": {}, "ext-test": {}}}`))
	w.mustApply(w.desired(`{"extensions": {"docker": {}}}`))
	if w.run.Called("docker rmi") || !w.kept()["ext-test"].Journal.Has(ext.KindImage, app) {
		t.Fatalf("the removal took the image, or its remnant lost it: %q %+v", w.run.Calls(), w.kept()["ext-test"].Journal)
	}
	w.edit("ext-test", func(m map[string]any) { delete(m, "capabilities"); delete(m, "requires") })
	w.run.On("docker", "info")
	w.run.On("docker", "image", "inspect", app)
	w.run.On("docker", "rmi")
	delete(w.pkgs.have, "ext-test-pkg")
	if err := w.e.Remove("ext-test", true); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	if !w.run.Called("docker rmi " + app) {
		t.Errorf("the image stayed: %q", w.run.Calls())
	}
	if kept := w.kept(); len(kept) != 0 {
		t.Errorf("a remnant after the purge: %+v", kept)
	}
}

// A package another journal holds stays when one extension is removed, and goes with the last (apt-get -s first).
func TestARemovalKeepsAPackageAnotherJournalHolds(t *testing.T) {
	w := newExtWorld(t)
	w.mustApply(w.desired(`{"extensions": {"ext-test": {}, "ext-dep": {}}}`))
	for _, id := range []string{"ext-test", "ext-dep"} {
		if err := w.e.update(id, func(inst *ext.Installed) {
			w.e.put(id, inst, entryWith(ext.KindPackage, "shared-pkg", ext.EntryData{Provenance: "created"}))
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.e.Remove("ext-dep", false); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	if slices.ContainsFunc(w.run.Calls(), func(c string) bool { return strings.HasPrefix(c, "apt-get") && strings.Contains(c, "shared-pkg") }) {
		t.Errorf("the package ext-test's journal holds was removed: %q", w.run.Calls())
	}
	if err := w.e.Remove("ext-test", false); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	if !w.run.Called("apt-get -s remove ext-test-pkg shared-pkg") || !w.run.Called("apt-get remove -y ext-test-pkg shared-pkg") {
		t.Errorf("the last holder's removal: %q", w.run.Calls())
	}
}

func dockerExtTest(w *extWorld, images map[string]any, compose bool) {
	w.t.Helper()
	writeTestFile(w.t, filepath.Join(w.catalog, "docker", ext.ManifestFile), `{"id": "docker", "version": "1.0.0", "name": "Docker",
  "description": "The engine, for the engine's tests.", "icon": "icon.png"}`, 0o644)
	writeIcon(w.t, filepath.Join(w.catalog, "docker"))
	docker := map[string]any{"images": images}
	if compose {
		writeTestFile(w.t, filepath.Join(w.catalog, "ext-test", ext.ComposeFile), "name: abox-ext-test\nservices:\n  app:\n    image: ${ABOX_IMAGE_APP:?abox sets it}\n"+ext.ComposeNetworks, 0o644)
	}
	w.edit("ext-test", func(m map[string]any) {
		m["requires"] = []any{"docker"}
		m["capabilities"] = map[string]any{"docker": docker}
	})
}

// The engine pulls each missing image before the services, never one it has; a failed pull retries after 5 s, then 15 s.
func TestTheConvergePullsTheImagesItDoesNotHaveBeforeTheServicesStart(t *testing.T) {
	w := newExtWorld(t)
	const app, db = "ghcr.io/o/app:1.0@sha256:" + testDigest, "docker.io/o/db:18@sha256:" + testDigest
	dockerExtTest(w, map[string]any{"app": app, "db": db}, false)
	var slept []time.Duration
	w.e.Sleep = func(d time.Duration) { slept = append(slept, d) }
	w.run.On("docker", "image", "inspect", app)
	w.run.On("docker", "image", "inspect", db).Exits(1)
	w.run.On("docker", "pull", "--quiet", db).Exits(1).Once()
	w.run.On("docker", "pull", "--quiet", db).Exits(1).Once()
	w.run.On("docker", "pull", "--quiet", db)
	w.mustApply(w.desired(`{"extensions": {"docker": {}, "ext-test": {}}}`))
	calls := w.run.Calls()
	pulls, up := 0, slices.Index(calls, "systemctl restart abox-ext-test.service")
	for i, c := range calls {
		switch {
		case strings.HasPrefix(c, "docker pull") && c != "docker pull --quiet "+db:
			t.Errorf("pulled what it has: %q", c)
		case strings.HasPrefix(c, "docker pull"):
			pulls++
			if up >= 0 && i > up {
				t.Errorf("a pull after the service started: %q", calls)
			}
		}
	}
	if pulls != 3 || !slices.Equal(slept, []time.Duration{5 * time.Second, 15 * time.Second}) {
		t.Errorf("%d pulls, waits %v: %q", pulls, slept, calls)
	}
	if !strings.Contains(w.out.String(), "the pull failed. Trying again in 15 s") {
		t.Errorf("not said:\n%s", w.text())
	}
}

func TestAPullThatKeepsFailingFailsTheConvergeNamingTheImage(t *testing.T) {
	w := newExtWorld(t)
	const db = "docker.io/o/db:18@sha256:" + testDigest
	dockerExtTest(w, map[string]any{"db": db}, false)
	w.run.On("docker", "image", "inspect").Exits(1)
	w.run.On("docker", "pull").Exits(1)
	err := w.e.Apply(w.desired(`{"extensions": {"docker": {}, "ext-test": {}}}`))
	if err == nil || !strings.Contains(err.Error(), "could not pull the image "+db+". Check access to the registry and the free disk space") {
		t.Fatalf("apply: %v", err)
	}
	if w.run.Called("systemctl restart abox-ext-test.service") {
		t.Errorf("the service started without its images: %q", w.run.Calls())
	}
}

// A removal takes the Compose project down by its labels before its units; with Docker down it says so and goes on.
func TestARemovalTakesTheComposeProjectDownBeforeItsUnits(t *testing.T) {
	w := newExtWorld(t)
	dockerExtTest(w, map[string]any{}, true)
	w.run.On("docker", "network", "ls")
	w.mustApply(w.desired(`{"extensions": {"docker": {}, "ext-test": {}}}`))
	if !w.state()["ext-test"].Journal.Has(ext.KindCompose, "abox-ext-test") {
		t.Fatalf("no entry for the project: %+v", w.state()["ext-test"].Journal)
	}
	w.run.On("docker", "info")
	w.run.On("docker", "compose")
	w.mustApply(w.desired(`{"extensions": {"docker": {}}}`))
	calls := w.run.Calls()
	down := slices.Index(calls, "docker compose -p abox-ext-test down --remove-orphans")
	unit := slices.Index(calls, "systemctl disable --now abox-ext-test.service")
	if down < 0 || unit < 0 || down > unit {
		t.Errorf("the project down at %d, the unit at %d: %q", down, unit, calls)
	}

	w = newExtWorld(t)
	dockerExtTest(w, map[string]any{}, true)
	w.run.On("docker", "network", "ls")
	w.mustApply(w.desired(`{"extensions": {"docker": {}, "ext-test": {}}}`))
	w.run.On("docker", "info").Exits(1)
	w.mustApply(w.desired(`{"extensions": {"docker": {}}}`))
	if w.run.Called("docker compose") || !strings.Contains(w.err.String(),
		"Docker is not running, so the Compose project abox-ext-test was not removed. Remove it later with docker compose -p abox-ext-test down --remove-orphans") {
		t.Errorf("%q\n%s", w.run.Calls(), w.text())
	}
	if _, ok := w.state()["ext-test"]; ok {
		t.Errorf("the removal stopped: %+v", w.state()["ext-test"])
	}
}

// Docker's progress lines are not the person's; the text of a failed command is.
func TestTheTakeDownOfAProjectShowsDockersTextOnlyWhenItFails(t *testing.T) {
	for _, code := range []int{0, 1} {
		w := newExtWorld(t)
		dockerExtTest(w, map[string]any{}, true)
		w.run.On("docker", "network", "ls")
		w.mustApply(w.desired(composeConfig))
		w.run.On("docker", "info")
		w.run.On("docker", "compose").Complains(" Network abox-ext-test_default  Removed \nError response from daemon: busy\n").Exits(code)
		err := w.e.Apply(w.desired(`{"extensions": {"docker": {}}}`))
		if shown := strings.Contains(w.text(), "Error response from daemon: busy"); (err != nil) != (code != 0) || shown != (code != 0) {
			t.Errorf("exit %d: %v\n%s", code, err, w.text())
		}
	}
}

// A purge takes the folders above its data that abox made, so that the id can be added again; never one that holds
// something, nor another id's.
func TestAPurgeLeavesNoEmptyFolderOfTheId(t *testing.T) {
	for _, held := range []bool{false, true} {
		w := newExtWorld(t)
		w.addOutside("deep", map[string][]byte{"extension.json": []byte(`{"id": "deep", "version": "1.0.0", "name": "Deep", "description": "d",
  "data": {"dirs": ["/var/lib/deep/a/data", "/var/lib/deep/b", "/var/backups/deep/dumps"]}}`)})
		w.mkdirs("/var/lib/other")
		w.mustApply(w.desired(`{"extensions": {"deep": {}}}`))
		for _, dir := range []string{"var/lib/deep/a/data", "var/lib/deep/b", "var/backups/deep/dumps"} {
			writeTestFile(t, filepath.Join(w.root, dir, "db"), "rows", 0o600)
		}
		if held {
			writeTestFile(t, filepath.Join(w.root, "var/lib/deep/a/theirs"), "x", 0o600)
		}
		if err := w.e.Remove("deep", true); err != nil {
			t.Fatalf("purge: %v\n%s", err, w.text())
		}
		want := []string{}
		if held {
			want = []string{"/var/lib/deep"}
		}
		if left := ext.PresentFolders(os.Lstat, w.root, "deep"); !slices.Equal(left, want) {
			t.Errorf("held %v: left %q", held, left)
		}
		for dir, stays := range map[string]bool{"var/lib/other": true, "var/lib": true, "var/backups": true, "var/lib/deep/a/theirs": held, "var/lib/deep/a/data": false} {
			if _, err := os.Lstat(filepath.Join(w.root, dir)); (err == nil) != stays {
				t.Errorf("held %v: %s there %v", held, dir, err == nil)
			}
		}
	}
}
