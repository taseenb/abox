package extflow

import (
	"maps"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// ext.list says which extensions have a data hook: the web offers Back up and Restore only there.
func TestTheListSaysWhichExtensionsHaveData(t *testing.T) {
	v := &View{Cat: ext.Catalog{
		"db":    {ID: "db", Data: &ext.Data{Backup: "hooks/backup", Restore: "hooks/restore"}},
		"dirs":  {ID: "dirs", Data: &ext.Data{Dirs: []string{"/var/lib/dirs"}}},
		"plain": {ID: "plain"},
	}}
	got := map[string]bool{}
	for _, x := range v.List().Extensions {
		got[x.ID] = x.Data
	}
	if want := map[string]bool{"db": true, "dirs": false, "plain": false}; !maps.Equal(got, want) {
		t.Fatalf("data = %v, want %v", got, want)
	}
}
