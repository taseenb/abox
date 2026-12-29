package ops

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
)

// ext.add refuses a second provider of a single contract; a second event source (multi) is added.

// outsideExt puts an outside extension (its manifest and icon, as approved) in the catalog and returns its installed record.
func (w *credWorld) outsideExt(id, more string) string {
	w.t.Helper()
	tree := filepath.Join(box.OutsideCatalog(w.d.P), id, ext.OutsideTree)
	if err := os.MkdirAll(tree, 0o700); err != nil {
		w.t.Fatal(err)
	}
	if !strings.Contains(more, `"icon"`) {
		more += `, "icon": "icon.png"`
		if err := os.WriteFile(filepath.Join(tree, "icon.png"), ext.PlaceholderIcon(), 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
	manifest := `{"id": "` + id + `", "version": "1.0.0", "name": "` + id + `", "description": "A provider."` + more +
		`, "services": {"` + id + `": {"run": ["/bin/true"]}}}` + "\n"
	if err := os.WriteFile(filepath.Join(tree, "extension.json"), []byte(manifest), 0o644); err != nil {
		w.t.Fatal(err)
	}
	digest := ext.DigestFiles(treeFiles(w.t, tree))
	src := fmt.Sprintf(`{"v": 1, "kind": "git", "location": "https://example.com/acme/%s", "ref": "main", "digest": %q,
  "files": 1, "bytes": 1, "added_at": "2026-11-10T00:00:00Z", "added_by": "tester", "via": "cli"}`, id, digest)
	if err := os.WriteFile(filepath.Join(box.OutsideCatalog(w.d.P), id, ext.SourceFile), []byte(src), 0o600); err != nil {
		w.t.Fatal(err)
	}
	resolved, _ := ext.Resolve(nil, nil, id)
	return fmt.Sprintf(`%q:{"v":3,"origin":"outside","version":"1.0.0","options_hash":%q,"status":"installed","digest":%q,`+
		`"journal":[{"n":1,"kind":"unit","key":"abox-%s.service","undo":"remove","gen":1}]}`, id, ext.Hash(resolved), digest, id)
}

// providersWorld: host-a, which provides repo-host@1, configured and installed; host-b and events-b in the catalog.
func providersWorld(t *testing.T) *credWorld {
	t.Helper()
	prev, dir := engine.ContractRegistry, contracttest.Registry(t)
	engine.ContractRegistry = func(string) string { return dir }
	t.Cleanup(func() { engine.ContractRegistry = prev })
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	record := w.outsideExt("host-a", `, "provides": {"repo-host@1": {"service": "host-a"}}`)
	w.outsideExt("host-b", `, "provides": {"repo-host@1": {"service": "host-b"}}`)
	w.outsideExt("events-b", `, "provides": {"trigger@1": {"service": "events-b"}}`)
	w.installed(record)
	named := strings.Replace(w.adminText(), `"extensions": {`, `"extensions": {"host-a": {}, `, 1)
	if err := os.WriteFile(w.adminFile(), []byte(named), 0o600); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestTheWebsAddRefusesASecondRepoHost(t *testing.T) {
	w := providersWorld(t)
	before := w.adminText()
	a, line := w.ask("ext.add", `{"id":"host-b","step":"plan"}`)
	want := "repo-host@1 can have only one provider on a box, but host-a and host-b provide it. Remove one of them first"
	if a.OK || a.Error.Kind != KindRefused || a.Error.Detail != want {
		t.Fatalf("a second repo host: %s", line)
	}
	if w.adminText() != before {
		t.Errorf("refused, yet the config is\n%s", w.adminText())
	}
	p := w.plan("ext.add", `{"id":"events-b","step":"plan"}`)
	if len(p.Plan.ExtensionErrors) > 0 {
		t.Errorf("a second event source: %v", p.Plan.ExtensionErrors)
	}
}
