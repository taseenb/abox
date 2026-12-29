package diag

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/ext"
)

// An installed outside extension whose abox range leaves out this abox fails its doctor row, naming both.
func TestTheDoctorFailsAnOutsideExtensionOutsideItsAboxRange(t *testing.T) {
	was := buildinfo.Version
	buildinfo.Version = "1.2.3"
	t.Cleanup(func() { buildinfo.Version = was })
	w := newDoctorWorld(t)
	w.writeManifest()
	w.addHello(false)
	files := helloFiles(t)
	files["extension.json"] = bytes.Replace(files["extension.json"], []byte(`"version": "1.0.0",`),
		[]byte(`"version": "1.0.0", "abox": ">=2.0.0",`), 1)
	cat := box.OutsideCatalog(w.p)
	w.write(strings.TrimPrefix(filepath.Join(cat, helloID, ext.OutsideTree, ext.ManifestFile), w.root+"/"), string(files["extension.json"]), 0o644)
	digest := ext.DigestFiles(files)
	w.write(strings.TrimPrefix(filepath.Join(cat, helloID, ext.SourceFile), w.root+"/"), fmt.Sprintf(`{"v": 1, "kind": "git",
  "location": "https://github.com/taseenb/abox-example-outside-hello", "ref": "v1.0.0", "commit": "1f7ed93", "digest": %q,
  "files": %d, "bytes": 1, "added_at": "2026-11-12T00:00:00Z", "added_by": "admin", "via": "cli"}`, digest, len(files)), 0o600)
	w.recordHello(digest)
	got := outsideChecks(w)
	if len(got) != 1 || got[0].Status != StatusFail || got[0].Name != "outside extension "+helloID ||
		!strings.HasSuffix(got[0].Detail, `extension.json:3:23: abox ">=2.0.0" does not include abox 1.2.3. Use a version of `+
			`the extension written for abox 1.2.3, or an abox version in that range`) {
		t.Errorf("checks: %s", showChecks(got))
	}
}
