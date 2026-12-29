package ext

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// Tree digest: sha256 of sorted PATH NUL SHA256(content) LF lines of every stored file; modes and empty dirs excluded; a
// link is refused.
func TestTreeDigest(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, data string, mode os.FileMode) {
		t.Helper()
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("b", "2", 0o644)
	write("a/x", "1", 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "empty"), 0o755)
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	want := "sha256:" + sum("a/x\x00"+sum("1")+"\n"+"b\x00"+sum("2")+"\n")
	got, err := TreeDigest(osReader(), dir)
	if err != nil || got != want {
		t.Fatalf("%q %v, want %q", got, err, want)
	}
	if err := os.Chmod(filepath.Join(dir, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if again, _ := TreeDigest(osReader(), dir); again != want {
		t.Fatalf("a mode changed the digest: %q", again)
	}
	// the tree as stored, every file: an author's tooling counts too
	write("tsconfig.json", "{}", 0o644)
	if changed, _ := TreeDigest(osReader(), dir); changed == want {
		t.Fatal("a stored tsconfig.json kept the digest: the digest must cover every stored file")
	}
	if err := os.Remove(filepath.Join(dir, "tsconfig.json")); err != nil {
		t.Fatal(err)
	}
	write("b", "3", 0o644)
	if changed, _ := TreeDigest(osReader(), dir); changed == want {
		t.Fatal("a changed byte kept the digest")
	}
	if err := os.Symlink("b", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := TreeDigest(osReader(), dir); err == nil || !strings.Contains(err.Error(), "link is not a regular file") {
		t.Fatalf("a link: %v", err)
	}
}

func TestTheRecordKeepsTheManifestAndItsJournal(t *testing.T) {
	doc, err := box.ReadInstance([]byte(`{"extensions": {
		"new": {"v": 3, "origin": "outside", "version": "2.0.0", "options_hash": "sha256:y", "status": "failed",
			"digest": "sha256:d", "manifest": {"id":"new","version":"2.0.0"},
			"journal": [{"n": 1, "kind": "file", "key": "~/.config/new/x", "undo": "remove", "gen": 1},
				{"n": 2, "kind": "unit", "key": "abox-new-db.service", "undo": "remove", "gen": 1}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	s, err := StateOf(doc)
	if err != nil {
		t.Fatal(err)
	}
	n := s["new"]
	if n.V != RecordVersion || n.Origin != OriginOutside || n.Digest != "sha256:d" || string(n.Manifest) != `{"id":"new","version":"2.0.0"}` ||
		!reflect.DeepEqual(n.All().Units, []string{"abox-new-db.service"}) || !reflect.DeepEqual(n.All().Files, []string{"~/.config/new/x"}) {
		t.Fatalf("read %+v", n)
	}
	m, err := n.RecordedManifest()
	if err != nil || m.ID != "new" || m.Version != "2.0.0" {
		t.Fatalf("the recorded manifest %+v %v", m, err)
	}
	obj := &box.Instance{}
	if err := SetRecords(obj, State{"new": n}, nil); err != nil {
		t.Fatal(err)
	}
	if back, err := StateOf(obj); err != nil || !reflect.DeepEqual(back["new"], n) {
		t.Fatalf("round trip %+v %v", back, err)
	}
}

// For the update from 0.43.1: the github record of that release has the key `aliases`, which no manifest has now.
func TestARecordedManifestWithAliasesIsRead(t *testing.T) {
	const manifest = `{"id":"x","version":"1.0.0",
		"options":{"auth":{"type":"string","enum":["app","token"],"aliases":{"pat":"token"},"default":"app","description":"How."}},
		"ops":{"use":{"args":{"mode":{"type":"string","description":"app or token.","enum":["app","token"],"aliases":{"pat":"token"}}}}}}`
	i := Installed{Manifest: json.RawMessage(manifest)}
	m, err := i.RecordedManifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Options) != 1 || len(m.Ops) != 1 {
		t.Errorf("options %v, ops %v", m.Options, m.Ops)
	}
	if i.Before() == nil {
		t.Error("the update sees no manifest before it")
	}
	if _, err := Parse([]byte(manifest), ""); err == nil {
		t.Error("a new manifest with aliases passes")
	}
}

// A record that is not version 3 is refused, never converted nor read empty.
func TestARecordOfAnotherVersionIsRefused(t *testing.T) {
	for _, c := range []struct{ name, doc, want string }{
		{"version 2", `{"extensions": {"new": {"v": 3, "version": "1.0.0", "status": "installed"},
			"old": {"v": 2, "origin": "abox", "version": "1.0.0", "status": "installed", "declared": {"units": ["abox-old.service"]}}}}`,
			"the instance manifest's extensions: the record of old is version 2, and this abox reads version 3. " +
				"Remove the extension with the release that wrote it, or reinstall the box"},
		{"no version", `{"extensions": {"old": {"version": "1.0.0", "status": "installed", "resources": {"units": ["abox-old.service"]}}}}`,
			"the record of old is version 0, and this abox reads version 3"},
	} {
		doc, err := box.ReadInstance([]byte(c.doc))
		if err != nil {
			t.Fatal(err)
		}
		for name, read := range map[string]func(*box.Instance) (State, error){"StateOf": StateOf, "KeptOf": KeptOf} {
			if s, err := read(doc); err == nil || s != nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s, %s: %v %v", c.name, name, s, err)
			}
		}
	}
}

// A record or the core is read strictly: an unknown key is refused by name; the core keeps a part it does not read.
func TestRecordsReadStrictly(t *testing.T) {
	doc, err := box.ReadInstance([]byte(`{"extensions": {"m": {"v": 3, "version": "1.0.0", "status": "installed",
		"journal": [{"n": 1, "kind": "plugin", "key": "p", "data": {"sha256": "aa"}, "undo": "remove", "gen": 1}]}},
		"core": {"journal": [], "units": {"abox-agentd.service": {"inputs": {"unit": "sha256:1"}, "owed": "restart"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	s, err := StateOf(doc)
	if err != nil {
		t.Fatal(err)
	}
	if s["m"].Plugins()["p"] != "aa" {
		t.Errorf("record %+v", s["m"])
	}
	if u, err := CoreUnitsOf(doc); err != nil || u["abox-agentd.service"].Owed != "restart" {
		t.Errorf("core units %+v %v", u, err)
	}
	for _, c := range []struct{ doc, want string }{
		{`{"extensions": {"m": {"v": 3, "status": "installed", "declared": {}}}}`, `the record of m is unreadable (json: unknown field "declared")`},
		{`{"extensions": {"m": {"v": 3, "status": "installed", "journal": [{"n": 1, "data": {"x": 1}}]}}}`, `unknown field "x"`},
		{`{"extensions": {"m": {"v": 3, "status": "installed", "inputs": []}}}`, `the record of m is unreadable`},
		{`{"extensions": {"m": {"v": 3, "status": "installed", "waiting_for": ["docker"]}}}`, `unknown field "waiting_for"`},
		{`{"extensions": {"m": {"v": 3, "status": "installed", "notify_owed": {}}}}`, `unknown field "notify_owed"`},
		{`{"extensions": {"m": {"v": 3, "status": "installed", "journal": [{"n": 1, "by": "hook"}]}}}`, `unknown field "by"`},
		{`{"extensions": {"m": {"v": 3, "status": "installed", "journal": [{"n": 1, "data": {"shim": true}}]}}}`, `unknown field "shim"`},
	} {
		doc, _ := box.ReadInstance([]byte(c.doc))
		if _, err := StateOf(doc); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.doc, err)
		}
	}
	doc, _ = box.ReadInstance([]byte(`{"core": {"units": {"u": {"owed": 1}}}}`))
	if _, err := CoreUnitsOf(doc); err == nil || !strings.Contains(err.Error(), "core.units") {
		t.Errorf("core units: %v", err)
	}
}

func TestAllHoldsEveryEntryOnce(t *testing.T) {
	inst := Installed{Journal: journalOf(nil,
		Resources{Packages: []Package{{"uidmap", "created"}}, Units: []string{"abox-x.service"}, Files: []string{"/f"},
			Agents: &AgentsState{Env: map[string]string{"X": "1"}}},
		Resources{Packages: []Package{{"docker-ce", "pre-existing"}, {"uidmap", "created"}}, Units: []string{"abox-x-db.service", "abox-x.service"},
			Files: []string{"/g"}})}
	want := Resources{Packages: []Package{{"uidmap", "created"}, {"docker-ce", "pre-existing"}}, Units: []string{"abox-x.service", "abox-x-db.service"},
		Files: []string{"/f", "/g"}, Agents: &AgentsState{Env: map[string]string{"X": "1"}}}
	if got := inst.All(); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v\nwant %+v", got, want)
	}
}

func TestTheCanonicalManifest(t *testing.T) {
	m := loadTestCatalog(t)["ext-test"]
	data, err := m.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(data, "x")
	if err != nil || back.ID != "ext-test" || len(back.Files) != 2 || strings.Contains(string(data), m.Dir) {
		t.Fatalf("%s %v", data, err)
	}
}

func recordOf(t *testing.T, m *Manifest) Installed {
	return recordHolding(t, m, whole(m))
}

func recordHolding(t *testing.T, m *Manifest, rs ...Resources) Installed {
	t.Helper()
	opts, problems := Resolve(m.Options, nil, m.ID)
	if problems != nil {
		t.Fatal(problems)
	}
	manifest, err := m.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return Installed{V: RecordVersion, Origin: OriginOutside, Version: m.Version, OptionsHash: Hash(opts), Status: StatusInstalled,
		Digest: "sha256:old", Manifest: manifest, Journal: journalOf(m, rs...)}
}

// journalOf: a gen-1 journal of m's data folders and images (m may be nil), then rs in converge order: All's inverse.
func journalOf(m *Manifest, rs ...Resources) Journal {
	var j Journal
	var seq int64
	add := func(kind, key string, d EntryData) {
		if !j.Has(kind, key) {
			j.Assert(Entry{Kind: kind, Key: key, Data: d}, 1, &seq)
		}
	}
	if m != nil {
		if m.Data != nil {
			for _, d := range m.Data.Dirs {
				add(KindDataDir, d, EntryData{})
			}
		}
		for _, ref := range m.ImageRefs() {
			add(KindImage, ref, EntryData{})
		}
	}
	each := func(kind string, list func(Resources) []string) {
		for _, r := range rs {
			for _, key := range list(r) {
				d := EntryData{}
				if kind == KindCredential {
					d.KeepWithData = m != nil && KeepsWithData(m, key)
				}
				add(kind, key, d)
			}
		}
	}
	each(KindDir, func(r Resources) []string { return r.Dirs })
	each(KindFile, func(r Resources) []string { return r.Files })
	each(KindCredential, func(r Resources) []string { return r.Credentials })
	each(KindUnit, func(r Resources) []string { return r.Units })
	each(KindAptSource, func(r Resources) []string { return r.AptSources })
	for _, r := range rs {
		for _, p := range r.Packages {
			add(KindPackage, p.Name, EntryData{Provenance: p.Provenance})
		}
	}
	each(KindUserUnit, func(r Resources) []string { return r.UserUnits })
	pieces := func(kind string, of func(piece string) (string, bool), data EntryData) {
		for _, r := range rs {
			for h, l := range r.Harness {
				for _, piece := range l {
					if name, ok := of(piece); ok {
						d := data
						if kind == KindPlugin {
							d.Harness = h
						}
						add(kind, name, d)
					}
				}
			}
		}
	}
	pieces(KindPlugin, PluginOfPiece, EntryData{SHA256: strings.Repeat("a", 64)})
	pieces(KindSkill, func(piece string) (string, bool) { return strings.CutPrefix(piece, "skill ") }, EntryData{})
	for _, r := range rs {
		if a := r.Agents; a != nil {
			add(KindAgents, AgentsKey, EntryData{Path: a.Path, Env: a.Env})
		}
	}
	return j
}

func whole(m *Manifest) Resources {
	r := Declares(m)
	if a := m.Agents; a != nil && len(a.Path)+len(a.Env) > 0 {
		r.Agents = &AgentsState{Path: a.Path, Env: a.Env}
	}
	return r
}

// A record that lacks what its manifest declares, at the same version, is healed.
func TestAPlanHealsARecordThatLacksADeclaration(t *testing.T) {
	cat := loadTestCatalog(t)
	m := cat["ext-test"]
	desired := Desired{}
	for _, id := range []string{"ext-test", "ext-dep"} {
		desired[id], _ = Resolve(cat[id].Options, nil, id)
	}
	state := State{"ext-test": recordOf(t, m), "ext-dep": recordOf(t, cat["ext-dep"])}
	if changes, err := Plan(cat, desired, state, nil, nil, nil); err != nil || len(changes) != 0 {
		t.Fatalf("a whole record: %+v %v", changes, err)
	}
	declared := whole(m)
	declared.Units = without(declared.Units, "abox-ext-test-worker.service")
	declared.Credentials = nil
	inst := recordHolding(t, m, declared)
	state["ext-test"] = inst
	if got := Lacking(inst, m); !reflect.DeepEqual(got, []string{"credential ext_test_db", "credential ext_test_secret", "unit abox-ext-test-worker.service"}) {
		t.Fatalf("lacking %q", got)
	}
	changes, err := Plan(cat, desired, state, nil, nil, nil)
	want := []string{"+ credential ext_test_db (not in its record)", "+ credential ext_test_secret (not in its record)",
		"+ unit abox-ext-test-worker.service (not in its record)"}
	if err != nil || len(changes) != 1 || changes[0].Action != ActionUpdate || changes[0].Why != "3 not in its record" ||
		!reflect.DeepEqual(changes[0].Lines, want) {
		t.Fatalf("plan %+v %v", changes, err)
	}

	state["ext-test"] = recordHolding(t, m, declared, Resources{Units: []string{"abox-ext-test-worker.service"},
		Credentials: []string{"ext_test_db", "ext_test_secret"}})
	if changes, err := Plan(cat, desired, state, nil, nil, nil); err != nil || len(changes) != 0 {
		t.Fatalf("a record holding them all: %+v %v", changes, err)
	}

	inst = recordHolding(t, m, declared)
	inst.Status = StatusFailed
	state["ext-test"] = inst
	if changes, err := Plan(cat, desired, state, nil, nil, nil); err != nil || len(changes) != 1 || changes[0].Why != "the last apply failed" ||
		len(changes[0].Lines) != 0 {
		t.Fatalf("an update for another reason: %+v %v", changes, err)
	}
}

// An update names each drop; kept credentials, agents' folders and shared or pre-existing packages stay on the box.
func TestAnUpdateDropsWhatTheNewManifestNoLongerDeclares(t *testing.T) {
	cat := loadTestCatalog(t)
	inst := recordHolding(t, cat["ext-test"], Resources{
		Packages: []Package{{"ext-test-pkg", "created"}, {"gone-pkg", "created"}, {"kept-pkg", "created"}, {"was-there", "pre-existing"}},
		Files:    []string{"/etc/abox/ext/ext-test/ext-test.conf", "~/.config/ext-test/agent.json"},
		Units:    []string{"abox-ext-test.service", "abox-ext-test-worker.service"}, UserUnits: []string{"ext-test-agent.service"},
		Credentials: []string{"ext_test_db", "ext_test_secret"}, Dirs: []string{"~/.config/ext-test"}, Harness: map[string][]string{AnyHarness: {"skill ext-test"}},
		Agents: &AgentsState{Path: []string{"/opt/abox/tools/ext-test"}}})
	depDeclared := whole(cat["ext-dep"])
	depDeclared.Packages = []Package{{"kept-pkg", "created"}}
	dep := recordHolding(t, cat["ext-dep"], depDeclared)
	state := State{"ext-test": inst, "ext-dep": dep}

	next := *cat["ext-test"]
	next.Version, next.Files, next.Credentials, next.Packages, next.Agents, next.Skills = "1.1.0", next.Files[:1], nil, nil, nil, nil
	next.Services = map[string]Service{"ext-test": next.Services["ext-test"]}
	newCat := Catalog{"ext-test": &next, "ext-dep": cat["ext-dep"]}
	desired := Desired{"ext-test": map[string]any{}, "ext-dep": map[string]any{}}
	for id, m := range newCat {
		desired[id], _ = Resolve(m.Options, nil, id)
	}

	dropped := Dropped(inst, &next)
	if !reflect.DeepEqual(dropped.Units, []string{"abox-ext-test-worker.service"}) || !reflect.DeepEqual(dropped.Files, []string{"~/.config/ext-test/agent.json"}) ||
		!reflect.DeepEqual(dropped.UserUnits, []string{"ext-test-agent.service"}) || len(dropped.Packages) != 4 || dropped.Agents == nil {
		t.Fatalf("dropped %+v", dropped)
	}
	changes, err := Plan(newCat, desired, state, nil, nil, nil)
	if err != nil || len(changes) != 1 || changes[0].Action != ActionUpdate || changes[0].Why != "version 1.0.0 -> 1.1.0" {
		t.Fatalf("plan %+v %v", changes, err)
	}
	want := []string{"- user unit ext-test-agent.service", "- unit abox-ext-test-worker.service", "- file ~/.config/ext-test/agent.json",
		"= kept: credential ext_test_db, no longer declared. It stays with the data", "- credential ext_test_secret",
		"- package ext-test-pkg", "- package gone-pkg", "= kept: ~/.config/ext-test, no longer declared",
		"- the agents' PATH /opt/abox/tools/ext-test", "- harness skill ext-test"}
	if !reflect.DeepEqual(changes[0].Lines, want) {
		t.Fatalf("lines %q\nwant  %q", changes[0].Lines, want)
	}

	same := State{"ext-test": recordOf(t, cat["ext-test"]), "ext-dep": dep}
	digest := func(d string) Digest {
		return func(id string) (string, error) {
			if id == "ext-test" {
				return d, nil
			}
			return "sha256:old", nil
		}
	}
	if changes, err := Plan(cat, desired, same, nil, nil, digest("sha256:old")); err != nil || len(changes) != 0 {
		t.Fatalf("the same folder %+v %v", changes, err)
	}
	if changes, err := Plan(cat, desired, same, nil, nil, digest("sha256:new")); err != nil || len(changes) != 1 || changes[0].Why != "its files changed" {
		t.Fatalf("a changed folder %+v %v", changes, err)
	}
}

func TestARemovalReadsTheRecord(t *testing.T) {
	cat := loadTestCatalog(t)
	inst := recordHolding(t, cat["ext-test"], Resources{Units: []string{"abox-ext-test.service"},
		Credentials: []string{"ext_test_db", "ext_test_secret"}}, Resources{Units: []string{"abox-ext-test-db.service"}})
	changes, err := Plan(Catalog{}, Desired{}, State{"ext-test": inst}, nil, nil, nil)
	if err != nil || len(changes) != 1 || changes[0].Action != ActionRemove {
		t.Fatalf("plan %+v %v", changes, err)
	}
	want := []string{"- unit abox-ext-test.service", "- unit abox-ext-test-db.service", "- credential ext_test_secret",
		"= data kept: /var/lib/ext-test (abox ext purge ext-test deletes it)"}
	if !reflect.DeepEqual(changes[0].Lines, want) {
		t.Fatalf("lines %q\nwant  %q", changes[0].Lines, want)
	}
	if purge := RemoveLines(inst, nil, nil, true); !contains(purge, "- credential ext_test_db") || !contains(purge, "- data /var/lib/ext-test") {
		t.Fatalf("purge %q", purge)
	}
	// a purge removes the images the record's manifest and the catalog's name, once each
	withImages := *cat["ext-test"]
	withImages.Capabilities = &Capabilities{Docker: &DockerAccess{Images: map[string]string{"db": dbImage}}}
	if purge := RemoveLines(inst, &withImages, nil, true); !contains(purge, "- image "+dbImage+", if present") {
		t.Fatalf("purge with images %q", purge)
	}
	if got := PurgedImages(&withImages, nil, &withImages); !reflect.DeepEqual(got, []string{dbImage}) {
		t.Errorf("PurgedImages %q", got)
	}
}

// The setters give back what the readers read (every section non-empty).
func TestTheSettersRoundTrip(t *testing.T) {
	data, err := os.ReadFile("../box/testdata/instance.json")
	if err != nil {
		t.Fatal(err)
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		t.Fatal(err)
	}
	s, err1 := StateOf(in)
	kept, err2 := KeptOf(in)
	u, err3 := CoreUnitsOf(in)
	if err := errors.Join(err1, err2, err3); err != nil || len(s) == 0 || len(u) == 0 {
		t.Fatalf("the fixture: %v %d %d", err, len(s), len(u))
	}
	out := &box.Instance{}
	if err := errors.Join(SetRecords(out, s, kept), SetCoreUnits(out, u)); err != nil {
		t.Fatal(err)
	}
	SetJournalSeq(out, JournalSeq(in, s, kept))
	written, err := out.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	back, err := box.ReadInstance(written)
	if err != nil {
		t.Fatal(err)
	}
	s2, _ := StateOf(back)
	kept2, _ := KeptOf(back)
	u2, _ := CoreUnitsOf(back)
	if !reflect.DeepEqual(s, s2) || !reflect.DeepEqual(kept, kept2) || !reflect.DeepEqual(u, u2) ||
		back.JournalN != JournalSeq(in, s, kept) {
		t.Errorf("round trip:\n%s", written)
	}
	if err := SetCoreUnits(back, nil); err != nil || back.Core != nil {
		t.Errorf("an empty core stays: %s %v", back.Core, err)
	}
}
