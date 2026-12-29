package diag

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

const helloID = "outside-hello"

func helloFiles(t *testing.T) map[string][]byte {
	t.Helper()
	dir := filepath.Join("..", "..", "testdata", "outside", helloID)
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = data
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func (w *doctorWorld) addHello(installed bool) string {
	w.t.Helper()
	files := helloFiles(w.t)
	cat := box.OutsideCatalog(w.p)
	for rel, data := range files {
		mode := os.FileMode(0o644)
		if strings.HasPrefix(rel, "hooks/") {
			mode = 0o755
		}
		w.write(strings.TrimPrefix(filepath.Join(cat, helloID, ext.OutsideTree, rel), w.root+"/"), string(data), mode)
	}
	digest := ext.DigestFiles(files)
	w.write(strings.TrimPrefix(filepath.Join(cat, helloID, ext.SourceFile), w.root+"/"), fmt.Sprintf(`{"v": 1, "kind": "git",
  "location": "https://github.com/taseenb/abox-example-outside-hello", "ref": "v1.0.0", "commit": "1f7ed93", "digest": %q,
  "files": %d, "bytes": 1, "added_at": "2026-11-12T00:00:00Z", "added_by": "admin", "via": "cli"}`, digest, len(files)), 0o600)
	if err := os.Chmod(cat, box.OutsideCatalogMode); err != nil {
		w.t.Fatal(err)
	}
	if installed {
		w.recordHello(digest)
	}
	return digest
}

// recordHello records hello installed: its journal holds its unit, then the entries given (",{…}" each).
func (w *doctorWorld) recordHello(digest string, entries ...string) {
	w.writeManifest(`,"extensions":{"` + helloID + `":{"v":3,"origin":"outside","version":"1.0.0","options_hash":"",` +
		`"status":"installed","digest":"` + digest + `","journal":[{"n":1,"kind":"unit","key":"abox-outside-hello.service","undo":"remove","gen":1}` + strings.Join(entries, "") + `]}}`)
}

func outsideChecks(w *doctorWorld) []Check {
	w.newDoctor()
	return w.checkup(func(d *Doctor) { d.checkOutside() }).Checks
}

func TestTheDoctorSaysNothingOfABoxWithoutOutsideExtensions(t *testing.T) {
	w := newDoctorWorld(t)
	w.writeManifest()
	if got := outsideChecks(w); len(got) != 0 {
		t.Errorf("no catalog: %s", showChecks(got))
	}
	if err := os.MkdirAll(filepath.Join(box.OutsideCatalog(w.p), ext.StagedDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := outsideChecks(w); len(got) != 0 {
		t.Errorf("an empty catalog: %s", showChecks(got))
	}
}

func TestTheDoctorChecksEachOutsideExtension(t *testing.T) {
	const name = "outside extension " + helloID
	for _, c := range []struct {
		name  string
		setup func(w *doctorWorld, digest string)
		want  func(w *doctorWorld, digest string) []Check
	}{
		{"installed as approved", nil, func(w *doctorWorld, _ string) []Check {
			return []Check{{StatusOK, name, "1.0.0, as approved (git https://github.com/taseenb/abox-example-outside-hello v1.0.0), 1 service in its sandbox", ""}}
		}},
		{"not installed", func(w *doctorWorld, _ string) {
			w.writeManifest()
		}, func(w *doctorWorld, _ string) []Check {
			return []Check{{StatusOK, name, "1.0.0, as approved (git https://github.com/taseenb/abox-example-outside-hello v1.0.0), not installed", ""}}
		}},
		{"its tree changed", func(w *doctorWorld, _ string) {
			w.write(strings.TrimPrefix(filepath.Join(box.OutsideCatalog(w.p), helloID, ext.OutsideTree, "hooks", "up"), w.root+"/"), "#!/bin/sh\necho changed\n", 0o755)
		}, func(w *doctorWorld, digest string) []Check {
			files := helloFiles(w.t)
			files["hooks/up"] = []byte("#!/bin/sh\necho changed\n")
			return []Check{{StatusFail, name, fmt.Sprintf("its tree changed since it was approved (%s, approved %s). Run sudo abox ext update %s --from SOURCE to replace it with an approved tree, or sudo abox ext remove %s to delete it",
				ext.DigestFiles(files), digest, helloID, helloID), ""}}
		}},
		{"no source.json", func(w *doctorWorld, _ string) {
			_ = os.Remove(filepath.Join(box.OutsideCatalog(w.p), helloID, ext.SourceFile))
		}, func(w *doctorWorld, _ string) []Check {
			return []Check{{StatusFail, name, "source.json: missing", ""}}
		}},
		{"its record is of another tree", func(w *doctorWorld, _ string) {
			w.recordHello("sha256:" + strings.Repeat("0", 64))
		}, func(w *doctorWorld, digest string) []Check {
			return []Check{{StatusWarn, name, "its tree (" + digest + ") is not the one installed (sha256:" + strings.Repeat("0", 64) +
				"). Run sudo abox config sync to install it", ""}}
		}},
		{"an account its packages made", func(w *doctorWorld, digest string) {
			w.write("etc/passwd", "root:x:0:0:root:/root:/bin/bash\n"+helloID+":x:120:120::/nonexistent:/usr/sbin/nologin\n", 0o644)
			w.recordHello(digest, `,{"n":2,"kind":"account","key":"`+helloID+`","undo":"remove","gen":1}`)
		}, func(w *doctorWorld, _ string) []Check {
			return []Check{{StatusOK, name, "1.0.0, as approved (git https://github.com/taseenb/abox-example-outside-hello v1.0.0), 1 service in its sandbox", ""}}
		}},
		{"an account it did not make", func(w *doctorWorld, digest string) {
			w.write("etc/passwd", "root:x:0:0:root:/root:/bin/bash\n"+helloID+":x:120:120::/nonexistent:/usr/sbin/nologin\n", 0o644)
			w.recordHello(digest) // it names its accounts: none
		}, func(w *doctorWorld, _ string) []Check {
			return []Check{{StatusFail, name, helloID + " is an account of this box (uid 120) that " + helloID + " did not make: its units would run as it, in view of its processes (choose another id, or remove the account)", ""}}
		}},
		{"a folder it made", func(w *doctorWorld, digest string) {
			w.write("var/cache/"+helloID+"/x", "", 0o644)
			w.recordHello(digest, `,{"n":2,"kind":"folder","key":"/var/cache/`+helloID+`","undo":"never","gen":1}`)
		}, func(w *doctorWorld, _ string) []Check {
			return []Check{{StatusOK, name, "1.0.0, as approved (git https://github.com/taseenb/abox-example-outside-hello v1.0.0), 1 service in its sandbox", ""}}
		}},
		{"a folder it did not make", func(w *doctorWorld, digest string) {
			w.write("var/cache/"+helloID+"/x", "", 0o644)
			w.recordHello(digest) // it names its folders: none
		}, func(w *doctorWorld, _ string) []Check {
			return []Check{{StatusFail, name, "/var/cache/" + helloID + " is not a folder " + helloID + " made (a package or a person made it after " + helloID + " was added): its hooks and units would share it (move it away, or remove " + helloID + ")", ""}}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newDoctorWorld(t)
			w.writeManifest()
			digest := w.addHello(true)
			if c.setup != nil {
				c.setup(w, digest)
			}
			wantChecks(t, outsideChecks(w), c.want(w, digest)...)
		})
	}
}

func TestTheDoctorSaysARecordedOutsideExtensionLostItsTree(t *testing.T) {
	w := newDoctorWorld(t)
	w.writeManifest()
	w.addHello(true)
	_ = os.RemoveAll(filepath.Join(box.OutsideCatalog(w.p), helloID))
	wantChecks(t, outsideChecks(w), Check{StatusFail, "outside extension " + helloID,
		"recorded as installed, but " + filepath.Join(box.OutsideCatalog(w.p), helloID) + " is gone. Add it again with sudo abox ext add --from SOURCE", ""})
}

// A stage removes staged trees older than an hour; one older than a day means no stage has run since.
func TestTheDoctorWarnsOfTreesStagedMoreThanADayAgo(t *testing.T) {
	w := newDoctorWorld(t)
	w.writeManifest()
	staged := filepath.Join(box.OutsideCatalog(w.p), ext.StagedDir)
	now := w.sess.Now()
	// prev: the previous trees an update kept, not staged
	for name, age := range map[string]time.Duration{"aaaa": 25 * time.Hour, ".prev-1": 48 * time.Hour, "bbbb": 23 * time.Hour, ext.PrevDir: 72 * time.Hour} {
		dir := filepath.Join(staged, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	wantChecks(t, outsideChecks(w), Check{StatusWarn, "outside extensions",
		staged + " holds 2 trees staged more than a day ago and never added (.prev-1 aaaa). The next sudo abox ext add --from removes them", ""})
	for _, name := range []string{"aaaa", ".prev-1", "bbbb"} {
		if _, err := os.Stat(filepath.Join(staged, name)); err != nil {
			t.Errorf("the doctor touched %s: %v", name, err)
		}
	}
}

// The repair never touches an outside extension's service: abox writes its unit, with its sandbox, at every apply.
func TestTheRepairLeavesAnOutsideServiceAsItIs(t *testing.T) {
	w := fixWorld(t)
	digest := w.addHello(true)
	w.writeManifest(strings.TrimSuffix(memoryInstalled, "}") + `,"` + helloID + `":{"v":3,"origin":"outside","version":"1.0.0",` +
		`"options_hash":"","status":"installed","digest":"` + digest + `","journal":[{"n":2,"kind":"unit","key":"abox-outside-hello.service","undo":"remove","gen":1}]}}`)
	w.newDoctor()
	w.d.opt.Fix = true
	mark := len(w.run.Calls())
	if err := w.d.Fix(w.repair()); err != nil {
		t.Fatal(err)
	}
	for _, call := range w.run.Calls()[mark:] {
		if strings.Contains(call, "outside-hello") {
			t.Errorf("a call for the healthy service: %q", call)
		}
	}
	if strings.Contains(w.out.String(), "sandbox") {
		t.Errorf("output %q", w.out.String())
	}
}
