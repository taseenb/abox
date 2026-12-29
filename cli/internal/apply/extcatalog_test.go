package apply

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func TestCatalogIsTheTreesOwn(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	cat, problems := Catalog(sys.OSFS{}, root, box.Paths{StateDir: t.TempDir()})
	if problems != nil {
		t.Fatalf("problems: %v", problems)
	}
	if got := strings.Join(cat.IDs(), " "); got != "claude-code docker github hindsight mise opencode" {
		t.Fatalf("ids: %s", got)
	}
	for _, id := range cat.IDs() {
		if cat[id].Origin != ext.OriginAbox {
			t.Errorf("%s: origin %q, want %q", id, cat[id].Origin, ext.OriginAbox)
		}
	}
}

func TestCatalogAddsTheOutsideEntries(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	p := box.Paths{StateDir: t.TempDir()}
	addOutside := func(id, digest string) {
		files := map[string][]byte{"extension.json": []byte(`{"id": "` + id + `", "version": "1.0.0", "name": "N", "description": "d", "icon": "icon.png", "requires": ["docker"]}`),
			"icon.png": ext.PlaceholderIcon()}
		if digest == "" {
			digest = ext.DigestFiles(files)
		}
		dir := filepath.Join(box.OutsideCatalog(p), id)
		if err := os.MkdirAll(filepath.Join(dir, ext.OutsideTree), 0o700); err != nil {
			t.Fatal(err)
		}
		for name, data := range files {
			if err := os.WriteFile(filepath.Join(dir, ext.OutsideTree, name), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		source := `{"v": 1, "kind": "dir", "location": "` + id + `", "digest": "` + digest + `", "files": 1, "bytes": 1,
  "added_at": "2026-11-19T00:00:00Z", "added_by": "admin", "via": "cli"}`
		if err := os.WriteFile(filepath.Join(dir, ext.SourceFile), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	addOutside("hello", "")
	addOutside("changed", "sha256:"+strings.Repeat("0", 64))
	cat, problems := Catalog(sys.OSFS{}, root, p)
	if problems != nil {
		t.Fatalf("problems: %v", problems)
	}
	if got := strings.Join(cat.IDs(), " "); got != "claude-code docker github hello hindsight mise opencode" {
		t.Fatalf("ids: %s", got)
	}
	if m := cat["hello"]; m.Origin != ext.OriginOutside || m.Source == nil || m.Source.Location != "hello" {
		t.Errorf("hello: %+v", m)
	}
	entries := Outside(sys.OSFS{}, root, p)
	if len(entries) != 2 || entries[0].ID != "changed" || !strings.Contains(strings.Join(entries[0].Problems, "\n"), "changed since it was approved") ||
		entries[1].ID != "hello" || entries[1].Problems != nil {
		t.Errorf("outside: %+v", entries)
	}
}

// Readers go through apply.Catalog (or CatalogAt), never ext.Load, so outside extensions reach them.
func TestOneCatalogLoader(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	var bad []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		if rel == filepath.Join("apply", "extcatalog.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, "ext.Load(") {
				bad = append(bad, rel+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if bad != nil {
		t.Errorf("load the catalog with apply.Catalog, not ext.Load:\n%s", strings.Join(bad, "\n"))
	}
}

// A refusal names the repo host by its manifest's name; one the catalog does not hold, by its id.
func TestHostTitleIsTheManifestsName(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	p := box.Paths{Tree: root, StateDir: t.TempDir()}
	for provider, want := range map[string]string{"github": "GitHub", "forge": "forge", "": "the repo host"} {
		if got := HostTitle(sys.OSFS{}, p, provider); got != want {
			t.Errorf("%q: %q, want %q", provider, got, want)
		}
	}
}

// A box with no repo host says the one wording, the catalog's repo hosts named (never ext add ID), and is
// still ErrNoRepoHost to its callers.
func TestRepoHostOfNamesTheCatalogsRepoHosts(t *testing.T) {
	tree, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	p := box.Paths{Root: t.TempDir(), Tree: tree, StateDir: t.TempDir()}
	h, err := RepoHostOf(sys.OSFS{}, p)
	if h != nil || !errors.Is(err, sys.ErrNoRepoHost) || err.Error() != "This box has no repo host. Run sudo abox ext add github to add one" {
		t.Fatalf("%v %v", h, err)
	}
	if got := NoRepoHost(sys.OSFS{}, p, " to ask"); got != "This box has no repo host to ask. Run sudo abox ext add github to add one" {
		t.Fatalf("%q", got)
	}
}
