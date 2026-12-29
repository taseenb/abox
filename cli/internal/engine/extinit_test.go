package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

func treeOf(o ext.Init, id, version string) (map[string][]byte, error) {
	files, err := o.Files(id, version)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, f := range files {
		out[f.Path] = f.Data
	}
	return out, nil
}

// ext init --service's folder works as an outside extension end to end; removed, nothing is left.
func TestExtInitsFolderAddsAndRemovesCleanly(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.exportsAre(`{"exports": {"op": ["hello"], "service": ["heartbeat"], "check": ["heartbeat"], "backup": [], "restore": []}}`)
	runs := w.sandboxed(&code)
	tree, err := treeOf(ext.Init{Service: true}, "hello", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	w.addOutside("hello", tree)
	d := w.desired(`{"extensions": {"hello": {}}}`)
	w.mustApply(d)

	unit := filepath.Join(w.p.Systemd, "abox-hello-heartbeat.service")
	if got := w.read(unit); !strings.Contains(got, "/runner/src/extmain.ts\" \"service\" \"heartbeat\"") {
		t.Errorf("its service's unit:\n%s", got)
	}
	inst := w.state()["hello"]
	r := inst.All()
	if inst.Status != ext.StatusInstalled || inst.Origin != ext.OriginOutside || inst.Version != "0.1.0" ||
		len(r.Files) != 0 || r.Agents != nil {
		t.Fatalf("record: %+v %+v", inst, r.Agents)
	}
	if len(*runs) != 0 {
		t.Fatalf("systemd-run calls: %q", *runs)
	}
	if changes, err := w.e.Plan(d); err != nil || len(changes) != 0 {
		t.Errorf("a second plan: %+v %v", changes, err)
	}

	w.mustApply(ext.Desired{})
	if len(*runs) != 0 {
		t.Fatalf("systemd-run calls: %q", *runs)
	}
	if _, err := os.Stat(unit); !os.IsNotExist(err) {
		t.Errorf("its unit is still there: %v", err)
	}
}

// ext init --provides trigger@1's folder: its data folder is its services' state folder (StateDirectory=); once systemd
// took it a converge leaves it alone, and a purge deletes (and names) both.
func TestAnOwnServicesStateFolderIsSystemdsAndThePurgeDeletesIt(t *testing.T) {
	w := newExtWorld(t)
	tree, err := treeOf(ext.Init{Provides: "trigger@1"}, "inbox", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	w.exportsAre(`{"exports": {"op": ["hello"], "service": ["heartbeat"], "check": ["heartbeat"], "backup": [], "restore": []}}`)
	w.addOutside("inbox", tree)
	w.mustApply(w.desired(`{"extensions": {"inbox": {}}}`))

	data, private := filepath.Join(w.root, "var/lib/inbox"), filepath.Join(w.root, "var/lib/private/inbox")
	for _, name := range []string{"abox-inbox-source.service", "abox-inbox-heartbeat.service"} {
		unit := w.read(filepath.Join(w.p.Systemd, name))
		if !strings.Contains(unit, "\nStateDirectory=inbox\nStateDirectoryMode=0700\n") || strings.Contains(unit, "BindPaths=") {
			t.Errorf("%s: its state folder, not bound in:\n%s", name, unit)
		}
	}
	if unit := w.read(filepath.Join(w.p.Systemd, "abox-inbox-source.service")); !strings.Contains(unit, `/services/source.ts" "`+w.root+`/run/inbox/contracts/trigger-1.sock" "/var/lib/inbox"`+"\n") {
		t.Errorf("the source's start:\n%s", unit)
	}
	if info, err := os.Lstat(data); err != nil || !info.IsDir() {
		t.Fatalf("abox makes the data folder before the first start: %v %v", info, err)
	}

	// the service's first start: systemd moves the folder to private/ID, links it, and gives it the account
	if err := os.MkdirAll(filepath.Dir(private), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(data, private); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("private/inbox", data); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(private, "inbox", "0001.json"), "{}", 0o644)
	tree["extension.json"] = []byte(strings.Replace(string(tree["extension.json"]), `"version": "0.1.0"`, `"version": "0.2.0"`, 1))
	w.addOutside("inbox", tree)
	w.mustApply(w.desired(`{"extensions": {"inbox": {}}}`))
	if target, err := os.Readlink(data); err != nil || target != "private/inbox" {
		t.Errorf("the converge changed systemd's link: %q %v", target, err)
	}

	w.mustApply(ext.Desired{})
	paths, _, _, err := w.e.PurgeTargets("inbox")
	if err != nil || !slices.Equal(paths, []string{data, private}) {
		t.Errorf("what a purge deletes: %q %v", paths, err)
	}
	if err := w.e.Remove("inbox", true); err != nil {
		t.Fatalf("purge: %v\n%s", err, w.text())
	}
	for _, p := range []string{data, private} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("purge left %s", p)
		}
	}
	if _, err := os.Lstat(filepath.Dir(private)); err != nil {
		t.Errorf("systemd's /var/lib/private is the box's: %v", err)
	}
}
