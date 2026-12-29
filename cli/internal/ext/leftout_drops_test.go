package ext

import (
	"encoding/json"
	"slices"
	"testing"
)

// An outside extension the catalog left out still requires what its record's manifest says.
func TestALeftOutExtensionsRequiresStillCount(t *testing.T) {
	record := func(m string) Installed {
		return Installed{V: RecordVersion, Origin: OriginOutside, Version: "1.0.0", Status: StatusInstalled, Manifest: json.RawMessage(m)}
	}
	state := State{
		"base": record(`{"id": "base", "version": "1.0.0"}`),
		"zapp": record(`{"id": "zapp", "version": "1.0.0", "requires": ["base"]}`),
	}
	cat := Catalog{"base": &Manifest{ID: "base", Version: "1.0.0", Origin: OriginOutside}} // zapp left out
	changes, err := Plan(cat, Desired{}, state, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, c := range changes {
		order = append(order, c.ID)
	}
	if !slices.Equal(order, []string{"zapp", "base"}) {
		t.Errorf("removal order %q, want the dependent first", order)
	}
	if got := cat.Dependents("base", state); !slices.Equal(got, []string{"zapp"}) {
		t.Errorf("dependents of base: %q", got)
	}
}

// An update's plan drops what the manifest it started from declared.
func TestAnUpdatesDropLinesReadThePreviousManifest(t *testing.T) {
	v1 := `{"id": "app", "version": "1.0.0", "credentials": {"app_key": {"generate": "hex32"}},
	  "data": {"dirs": ["/var/lib/app", "/var/backups/app"]}}`
	v2 := &Manifest{ID: "app", Version: "1.1.0", Data: &Data{Dirs: []string{"/var/backups/app"}}}
	raw, err := v2.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	// 1.0.0 made data folders and a credential; the failed update to 1.1.0 keeps its manifest as previous
	inst := Installed{V: RecordVersion, Version: "1.1.0", Status: StatusFailed, Manifest: raw, Previous: json.RawMessage(v1),
		Journal: Journal{{N: 1, Kind: KindDataDir, Key: "/var/lib/app", Undo: UndoPurge, Gen: 1},
			{N: 2, Kind: KindDataDir, Key: "/var/backups/app", Undo: UndoPurge, Gen: 1},
			{N: 3, Kind: KindCredential, Key: "app_key", Undo: UndoRemove, Gen: 1}}}
	want := []string{"- credential app_key", "= kept: data /var/lib/app, no longer declared. Run sudo abox ext purge app to delete it"}
	if got := DropLines(inst, v2, nil); !slices.Equal(got, want) {
		t.Errorf("drop lines %q, want %q", got, want)
	}
	inst.Previous = nil // the failed record's own manifest says nothing of either
	if got := DropLines(inst, v2, nil); !slices.Equal(got, []string{"= kept: credential app_key, no longer declared. It stays with the data"}) {
		t.Errorf("without the previous manifest: %q", got)
	}
	// what an earlier update left on the box
	inst.Previous = json.RawMessage(v1)
	inst.Journal = append(inst.Journal, Entry{N: 4, Kind: KindCredential, Key: "app_old", Data: EntryData{KeepWithData: true, Left: true}, Undo: UndoPurge, Gen: 1},
		Entry{N: 5, Kind: KindDataDir, Key: "/var/lib/old", Data: EntryData{Left: true}, Undo: UndoPurge, Gen: 1})
	// a purge's entries: both manifests' data folders and the left one, and the kept credential (app_key is not kept: a
	// removal takes it)
	dirs, _, creds := inst.Purges()
	if !slices.Equal(dirs, []string{"/var/lib/app", "/var/backups/app", "/var/lib/old"}) || !slices.Equal(creds, []string{"app_old"}) {
		t.Errorf("purges %q %q", dirs, creds)
	}
}
