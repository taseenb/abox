package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

func (w *extWorld) edit(id string, change func(m map[string]any)) {
	w.t.Helper()
	file := filepath.Join(w.catalog, id, ext.ManifestFile)
	var m map[string]any
	data, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(data, &m)
	}
	if err != nil {
		w.t.Fatal(err)
	}
	change(m)
	if data, err = json.MarshalIndent(m, "", "  "); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o644); err != nil {
		w.t.Fatal(err)
	}
	if err := w.e.Load(); err != nil {
		w.t.Fatalf("%v\n%s", err, w.err.String())
	}
}

func object(m map[string]any, key string) map[string]any { return m[key].(map[string]any) }

// bothData: data folders in the agents' home and outside it, which a manifest with data hooks may not have.
func bothData(m map[string]any) {
	m["data"] = map[string]any{"dirs": []any{"/var/lib/ext-test", "~/.local/share/ext-test"}}
}

func there(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	return err == nil
}

func TestAnUpdateRemovesWhatTheNewManifestDrops(t *testing.T) {
	w := newExtWorld(t)
	w.mustApply(w.desired(extTestConfig))
	data := filepath.Join(w.root, "var/lib/ext-test")
	writeTestFile(t, filepath.Join(data, "db"), "rows", 0o600)

	w.edit("ext-test", func(m map[string]any) {
		m["version"] = "1.1.0"
		m["files"] = m["files"].([]any)[:1]
		delete(object(m, "services"), "worker")
	})
	d := w.desired(extTestConfig)
	changes, err := w.e.Plan(d)
	if err != nil || len(changes) != 1 || changes[0].Action != ext.ActionUpdate ||
		!slices.Equal(changes[0].Lines, []string{"- unit abox-ext-test-worker.service", "- file ~/.config/ext-test/agent.json"}) {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	w.mustApply(d)
	worker, agentFile := filepath.Join(w.p.Systemd, "abox-ext-test-worker.service"), filepath.Join(w.home, ".config/ext-test/agent.json")
	if there(t, worker) || there(t, agentFile) || !there(t, filepath.Join(w.p.Systemd, "abox-ext-test.service")) {
		t.Errorf("after 1.1.0: the worker %v, the agents' file %v (both gone), the service (kept)", there(t, worker), there(t, agentFile))
	}
	if !w.run.Called("systemctl disable --now abox-ext-test-worker.service") || slices.Contains(w.recorded("units", ""), "abox-ext-test-worker.service") {
		t.Errorf("the worker: %q %q", w.run.Calls(), w.recorded("units", ""))
	}
	inst := w.state()["ext-test"]
	if inst.Version != "1.1.0" || inst.Status != ext.StatusInstalled || slices.Contains(inst.All().Units, "abox-ext-test-worker.service") ||
		slices.Contains(inst.All().Files, "~/.config/ext-test/agent.json") {
		t.Errorf("record after 1.1.0: %+v", inst)
	}

	w.edit("ext-test", func(m map[string]any) {
		m["version"] = "1.2.0"
		delete(object(m, "services"), "agent")
		delete(m, "credentials")
		delete(m, "packages")
		delete(m, "agents")
	})
	changes, err = w.e.Plan(d)
	want := []string{"- user unit ext-test-agent.service", "= kept: credential ext_test_db, no longer declared. It stays with the data",
		"- credential ext_test_secret", "- package ext-test-pkg", "= kept: ~/.config/ext-test, no longer declared",
		"- the agents' PATH " + w.p.Tree + "/tools/ext-test, environment EXT_TEST_HOME EXT_TEST_LEVEL"}
	if err != nil || len(changes) != 1 || !slices.Equal(changes[0].Lines, want) {
		t.Fatalf("plan: %+v %v\nwant %q", changes, err, want)
	}
	w.mustApply(d)
	if there(t, filepath.Join(w.home, ".config/systemd/user/ext-test-agent.service")) || !w.run.Called("systemctl --user disable --now ext-test-agent.service") {
		t.Errorf("the user unit: %q", w.run.Calls())
	}
	if w.e.B.Store.Has("ext_test_secret") || !w.e.B.Store.Has("ext_test_db") {
		t.Error("credentials: the plain one goes, the one kept with the data stays")
	}
	if !w.run.Called("apt-get remove -y ext-test-pkg") || slices.Contains(w.recorded("packages", "name"), "ext-test-pkg") {
		t.Errorf("the package: %q", w.run.Calls())
	}
	if !there(t, filepath.Join(w.home, ".config/ext-test")) || !there(t, filepath.Join(data, "db")) {
		t.Error("the agents' folder and the data stay")
	}
	inst = w.state()["ext-test"]
	if r := inst.All(); r.UserUnits != nil || r.Credentials != nil || r.Packages != nil || r.Dirs != nil || r.Agents != nil {
		t.Errorf("record after 1.2.0: %+v", inst)
	}
	if sum := w.read(filepath.Join(w.p.Etc, SummaryFile)); strings.Contains(sum, "EXT_TEST_LEVEL") {
		t.Errorf("the summary keeps the agents' variables:\n%s", sum)
	}

	if changes, err := w.e.Plan(d); err != nil || len(changes) != 0 {
		t.Fatalf("second plan: %+v %v", changes, err)
	}
}

func TestAChangedFolderOfTheSameVersionIsAnUpdate(t *testing.T) {
	w := newExtWorld(t)
	d := w.desired(extTestConfig)
	w.mustApply(d)
	writeTestFile(t, filepath.Join(w.catalog, "ext-test/files/conf.tmpl"), "greeting={{options.greeting}}!\n", 0o644)
	if err := w.e.Load(); err != nil { // the next run reads the catalog again
		t.Fatal(err)
	}
	changes, err := w.e.Plan(d)
	if err != nil || len(changes) != 1 || changes[0].Action != ext.ActionUpdate || changes[0].Why != "its files changed" || len(changes[0].Lines) != 0 {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	w.mustApply(d)
	if got := w.read(filepath.Join(w.p.Etc, "ext/ext-test/ext-test.conf")); got != "greeting=hi!\n" {
		t.Errorf("rendered %q", got)
	}
	if changes, err := w.e.Plan(d); err != nil || len(changes) != 0 {
		t.Fatalf("second plan: %+v %v", changes, err)
	}
}

// With the folder gone, removal and purge read the record: no hook runs; the removal keeps the manifest (its remnant)
// so the purge later finds the data and the kept credential.
func TestRemoveAndPurgeWithTheFolderGone(t *testing.T) {
	w := newExtWorld(t)
	w.edit("ext-test", bothData)
	w.mustApply(w.desired(extTestConfig))
	data, agentsData := filepath.Join(w.root, "var/lib/ext-test"), filepath.Join(w.home, ".local/share/ext-test")
	for _, dir := range []string{data, agentsData} {
		writeTestFile(t, filepath.Join(dir, "db"), "rows", 0o600)
	}
	for _, id := range []string{"ext-test", "ext-dep"} {
		if err := os.RemoveAll(filepath.Join(w.catalog, id)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.e.Load(); err != nil {
		t.Fatal(err)
	}
	changes, err := w.e.Plan(ext.Desired{})
	if err != nil || len(changes) != 1 || changes[0].Action != ext.ActionRemove ||
		!slices.Contains(changes[0].Lines, "- credential ext_test_secret") {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	ran := len(w.run.Calls())
	w.mustApply(ext.Desired{})
	for _, c := range w.run.Calls()[ran:] {
		if strings.Contains(c, "/hooks/") {
			t.Errorf("a hook ran: %s", c)
		}
	}
	for _, p := range []string{filepath.Join(w.p.Etc, "ext/ext-test/ext-test.conf"), filepath.Join(w.home, ".config/ext-test/agent.json"),
		filepath.Join(w.p.Systemd, "abox-ext-test.service"), filepath.Join(w.home, ".config/systemd/user/ext-test-agent.service")} {
		if there(t, p) {
			t.Errorf("still there: %s", p)
		}
	}
	if w.e.B.Store.Has("ext_test_secret") || !w.e.B.Store.Has("ext_test_db") || !w.run.Called("apt-get remove -y ext-test-pkg") {
		t.Errorf("credentials and package: %q", w.run.Calls())
	}
	if !strings.Contains(w.out.String(), "kept the data of ext-test") {
		t.Errorf("output:\n%s", w.text())
	}
	kept, err := ext.KeptOf(w.manifest())
	if err != nil || kept["ext-test"].Manifest == nil || len(w.state()) != 0 {
		t.Fatalf("the kept record %+v %v", kept, err)
	}

	delete(w.pkgs.have, "ext-test-pkg") // apt-get removed it
	paths, _, creds, err := w.e.PurgeTargets("ext-test")
	if err != nil || !slices.Equal(paths, []string{data, agentsData}) || !slices.Equal(creds, []string{"ext_test_db"}) {
		t.Fatalf("purge targets %q %q %v", paths, creds, err)
	}
	if err := w.e.Remove("ext-test", true); err != nil {
		t.Fatalf("purge: %v\n%s", err, w.text())
	}
	if there(t, data) || there(t, agentsData) || w.e.B.Store.Has("ext_test_db") {
		t.Error("the purge left the data or the kept credential")
	}
	if kept, err := ext.KeptOf(w.manifest()); err != nil || len(kept) != 0 {
		t.Errorf("the kept record after the purge: %+v %v", kept, err)
	}
}
