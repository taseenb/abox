package extflow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func recordOf(entries ...ext.Entry) ext.Installed { return ext.Installed{Journal: entries} }

func TestTakesNamesOnlyWhatIsSomebodyElses(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "var", "lib", "redis"), 0o755); err != nil {
		t.Fatal(err)
	}
	pkg := func(provenance string) ext.Entry {
		return ext.Entry{Kind: ext.KindPackage, Key: "redis", Data: ext.EntryData{Provenance: provenance}}
	}
	folder := &ext.Manifest{ID: "foo", Packages: &ext.Packages{Apt: []string{"redis"}}, Data: &ext.Data{Dirs: []string{"/var/lib/redis"}}}
	key := &ext.Manifest{ID: "foo", Credentials: map[string]ext.Credential{"foo_bar_key": {Supplied: true}}}
	sealed := ext.State{"foo-bar": recordOf(ext.Entry{Kind: ext.KindCredential, Key: "foo_bar_key", Data: ext.EntryData{KeepWithData: true}})}
	own := ext.State{"foo": sealed["foo-bar"]}
	installed, before, made := recordOf(pkg("created")), recordOf(pkg("pre-existing")), recordOf(pkg("pre-existing"), ext.Entry{Kind: ext.KindDataDir, Key: "/var/lib/redis"})
	for _, c := range []struct {
		name string
		m    *ext.Manifest
		rec  *ext.Installed
		kept ext.State
		want string
	}{
		{"a folder with no record", folder, nil, nil, "/var/lib/redis exists"},
		{"a package that was there before", folder, &before, nil, "/var/lib/redis exists"},
		{"a package it installed", folder, &installed, nil, ""},
		{"a folder it made", folder, &made, nil, ""},
		{"a removed extension's credential", key, nil, sealed, "still sealed for foo-bar. Run sudo abox ext purge foo-bar"},
		{"its own credential", key, nil, own, ""},
	} {
		v := &View{P: box.Paths{Root: root}, Cat: ext.Catalog{}, State: ext.State{}, Kept: c.kept}
		got := strings.Join(v.takes(Env{S: sys.Session{FS: sys.OSFS{NoSync: true}}}, c.m, c.rec), "\n")
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
