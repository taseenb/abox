package config

import (
	"testing"

	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/syncstate"
)

// From a client the box's side is its admin's tree; on the box the deployed set stays the box's side.
func TestTheBoxSideIsItsAdminsTreeFromAClient(t *testing.T) {
	state := func() *ops.ConfigSyncState {
		return &ops.ConfigSyncState{
			Files:        syncstate.Manifest{"config.json": "c", "opencode/plugin/x.js": "x", "prompts/a.md": "a"},
			Content:      map[string][]byte{"config.json": []byte("c"), "opencode/plugin/x.js": []byte("x"), "prompts/a.md": []byte("a")},
			AdminFiles:   syncstate.Manifest{"config.json": "c", "prompts/a.md": "a2"},
			AdminContent: map[string][]byte{"prompts/a.md": []byte("a2")},
		}
	}
	st := state()
	boxSideOf(st, false)
	if _, ok := st.Files["opencode/plugin/x.js"]; ok || st.Content["opencode/plugin/x.js"] != nil || string(st.Content["prompts/a.md"]) != "a2" ||
		st.Files["prompts/a.md"] != "a2" || string(st.Content["config.json"]) != "c" {
		t.Fatalf("from a client: %+v", st)
	}
	st = state()
	boxSideOf(st, true)
	if st.Files["opencode/plugin/x.js"] != "x" || string(st.Content["prompts/a.md"]) != "a" {
		t.Fatalf("on the box: %+v", st)
	}
}
