package skillscmd

import (
	"testing"

	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/syncstate"
)

// A manifest row with no folder on the box is not "in sync": the list says the box has no copy.
func TestAListedSkillWithNoFolderIsNotInSync(t *testing.T) {
	st := &ops.SkillsState{Skills: []ops.SkillRow{
		{Name: "gone", Owner: "admin", Files: syncstate.Manifest{}},
		{Name: "theirs", Owner: "extension:docker", Files: syncstate.Manifest{}},
		{Name: "here", Owner: "admin", Files: syncstate.Manifest{"SKILL.md": "h"}, InSync: true},
	}}
	v := &views{st: st, owned: map[string]string{"theirs": "docker"}, base: syncstate.Manifest{"here/SKILL.md": "h"},
		local: syncstate.Manifest{"here/SKILL.md": "h"}, far: syncstate.Manifest{"here/SKILL.md": "h"}}
	got := map[string]string{}
	for _, r := range v.list().Skills {
		got[r.Name] = r.Sync
	}
	if got["gone"] != noFolder || got["theirs"] != noFolder || got["here"] != "in sync" {
		t.Fatalf("rows: %v", got)
	}
}
