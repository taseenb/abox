package configsync

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

const (
	synced  = "{\n  \"limits\": {}\n}\n"
	changed = "{\n  \"limits\": {},\n  \"extensions\": {\"h\": {\"models\": {\"default\": \"acme/coder\"}}}\n}\n"
)

// pullHome: home's ~/.abox/config.json is here, and the record of the last sync with prod says synced was the file
// then (with a prompt's hash besides).
func pullHome(t *testing.T, here string) string {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".abox"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".abox", "config.json"), []byte(here), 0o600); err != nil {
		t.Fatal(err)
	}
	m := syncstate.Manifest{KeyConfig: syncstate.Hash([]byte(synced)), "prompts/lead.md": "p"}
	if err := syncstate.Save(sys.OSFS{NoSync: true}, ClientStateFile(home, "prod"), m); err != nil {
		t.Fatal(err)
	}
	return home
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The box's config.json comes here as config sync would pull it: only when this copy is the last sync's; the record
// takes its hash, every other file's kept.
func TestPullBringsTheBoxsFileWhenThisCopyIsTheLastSyncs(t *testing.T) {
	fsys := sys.OSFS{NoSync: true}
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	file := func(home string) string { return filepath.Join(home, ".abox", "config.json") }

	home := pullHome(t, synced)
	got, backup, err := Pull(fsys, home, "prod", []byte(changed), now)
	if err != nil || got != Brought || read(t, file(home)) != changed || backup != filepath.Join(home, ".abox", "backups", "config-20261204T100000Z") ||
		read(t, filepath.Join(backup, "config.json")) != synced {
		t.Fatalf("brought: %v %q %v", got, backup, err)
	}
	m, _ := syncstate.Load(fsys, ClientStateFile(home, "prod"))
	if m[KeyConfig] != syncstate.Hash([]byte(changed)) || m["prompts/lead.md"] != "p" || read(t, ClientBaseFile(home, "prod")) != changed {
		t.Errorf("the record: %v", m)
	}
	// the box's file is the last sync's: nothing to bring
	home = pullHome(t, synced)
	if got, _, err := Pull(fsys, home, "prod", []byte(synced), now); err != nil || got != NotChanged {
		t.Errorf("not changed: %v %v", got, err)
	}
	// this copy is the box's already: only the record follows
	home = pullHome(t, changed)
	if got, _, err := Pull(fsys, home, "prod", []byte(changed), now); err != nil || got != Recorded || read(t, ClientBaseFile(home, "prod")) != changed {
		t.Errorf("recorded: %v %v", got, err)
	}
	// changed here too: left for config sync, nothing written
	edited := "{\"limits\": {\"daily\": 3}}\n"
	home = pullHome(t, edited)
	if got, _, err := Pull(fsys, home, "prod", []byte(changed), now); err != nil || got != ChangedHere || read(t, file(home)) != edited {
		t.Errorf("changed here: %v %v", got, err)
	}
	if m, _ := syncstate.Load(fsys, ClientStateFile(home, "prod")); m[KeyConfig] != syncstate.Hash([]byte(synced)) {
		t.Errorf("the record moved: %v", m)
	}
}
